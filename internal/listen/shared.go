package listen

// Hearing a camera through the watcher's connection: the ffmpeg that reads the
// pictures decodes the sound too and writes it here, and the ear reads it from
// here, so the camera is asked for its stream once. Nothing that writes here
// ever waits.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
)

// sharedMost is the most sound that waits for an ear: ten seconds.
const sharedMost = 10 * 64000

// errAlone says the sound cannot come with the pictures: the ear opens the
// camera itself.
var errAlone = errors.New("the sound has a connection of its own")

// Shared is the sound of one camera as the watcher hands it on. It is what
// capture.SoundSink asks for.
type Shared struct {
	camera string
	wanted func() bool
	log    *slog.Logger

	mu      sync.Mutex
	run     *sharedRun // the ffmpeg running with sound, nil for none
	none    bool       // the camera has no sound track
	alone   bool       // the pictures come only without it
	changed chan struct{}
	next    chan struct{} // closed when the next run's first sound comes
	dropped int64         // bytes thrown away because the ear was behind
}

// Shared is the sound of the camera called name, made when first asked for. An
// ear whose Camera holds it listens through it.
func (h *Hub) Shared(name string) *Shared {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.shared[name]
	if s == nil {
		s = &Shared{camera: name, log: h.o.Log, changed: make(chan struct{}), next: make(chan struct{}),
			wanted: func() bool { why, _ := h.blocked(); return why == "" }}
		h.shared[name] = s
	}
	return s
}

// Wanted says whether the sound would be listened to now.
func (s *Shared) Wanted() bool { return s.wanted() }

// Run starts taking the sound of a new ffmpeg.
func (s *Shared) Run() io.WriteCloser {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &sharedRun{s: s, more: make(chan struct{}, 1)}
	if s.run != nil {
		s.run.end()
	}
	s.run, s.none, s.alone = r, false, false
	s.signal()
	return r
}

// NoSound says the camera has no sound track.
func (s *Shared) NoSound() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.none, s.alone = true, false
	s.signal()
}

// Alone says the ear has to open the camera itself.
func (s *Shared) Alone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alone {
		s.log.Warn("the pictures only come without the sound; the sound has a connection of its own", "camera", s.camera)
	}
	s.alone, s.none = true, false
	s.signal()
}

// Dropped is how many bytes of sound were thrown away because the ear was
// behind.
func (s *Shared) Dropped() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

// forget drops what was learned of the camera: a new ear means that it is new
// or its settings have changed.
func (s *Shared) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.none, s.alone = false, false
}

// sound is closed once an ffmpeg that has not given any sound yet does.
func (s *Shared) sound() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}

// signal wakes whoever waits in open. The caller holds mu.
func (s *Shared) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// open waits until the watcher has sound to give and returns it from now on.
func (s *Shared) open(ctx context.Context) (Stream, error) {
	for {
		s.mu.Lock()
		switch {
		case s.run != nil:
			st := s.run.attach(ctx)
			s.mu.Unlock()
			return st, nil
		case s.none:
			s.mu.Unlock()
			return nil, ErrNoSound
		case s.alone:
			s.mu.Unlock()
			return nil, errAlone
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// sharedRun is the sound of one ffmpeg. All but more is under s.mu.
type sharedRun struct {
	s      *Shared
	reader *sharedStream // who reads it, nil for nobody
	buf    []byte        // waiting for the reader
	total  int64         // bytes written so far, to keep samples whole
	skip   bool          // the next byte is the second half of a sample
	gapped bool          // some was thrown away since the reader last asked
	ended  bool
	more   chan struct{}
}

// Write keeps the sound for the reader. It never waits: with no reader the
// sound is let go, and a reader that is behind loses the oldest.
func (r *sharedRun) Write(p []byte) (int, error) {
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(p)
	if r.total == 0 && n > 0 {
		close(s.next)
		s.next = make(chan struct{})
	}
	r.total += int64(n)
	if r.reader == nil || r.ended || n == 0 {
		return n, nil
	}
	if r.skip {
		p, r.skip = p[1:], false
	}
	r.buf = append(r.buf, p...)
	if len(r.buf) > sharedMost {
		// Down to half, in whole samples.
		cut := (len(r.buf) - sharedMost/2 + 1) &^ 1
		r.buf = r.buf[:copy(r.buf, r.buf[cut:])]
		r.gapped = true
		if s.dropped == 0 {
			s.log.Warn("the box cannot keep up with the sound; some of it is not listened to", "camera", s.camera)
		}
		s.dropped += int64(cut)
	}
	r.wake()
	return n, nil
}

// Close says this ffmpeg has ended.
func (r *sharedRun) Close() error {
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	r.end()
	if s.run == r {
		s.run = nil
		s.signal()
	}
	if s.dropped > 0 {
		s.log.Debug("sound that was not listened to", "camera", s.camera, "bytes", s.dropped)
	}
	return nil
}

// end lets the reader finish what waits. The caller holds s.mu.
func (r *sharedRun) end() {
	r.ended = true
	r.wake()
}

func (r *sharedRun) wake() {
	select {
	case r.more <- struct{}{}:
	default:
	}
}

// attach makes a reader of the sound from here on. The caller holds s.mu.
func (r *sharedRun) attach(ctx context.Context) *sharedStream {
	st := &sharedStream{ctx: ctx, r: r}
	r.reader, r.buf, r.gapped = st, nil, false
	r.skip = r.total%2 != 0
	return st
}

// sharedStream is one opening of a camera's shared sound.
type sharedStream struct {
	ctx context.Context
	r   *sharedRun
}

// Read gives whole samples, and waits for them.
func (st *sharedStream) Read(p []byte) (int, error) {
	r := st.r
	for {
		if st.ctx.Err() != nil {
			return 0, io.EOF
		}
		r.s.mu.Lock()
		switch {
		case r.reader != st:
			r.s.mu.Unlock()
			return 0, io.EOF
		case len(r.buf) >= 2:
			n := min(len(p), len(r.buf)) &^ 1
			copy(p, r.buf[:n])
			r.buf = r.buf[:copy(r.buf, r.buf[n:])]
			r.s.mu.Unlock()
			return n, nil
		case r.ended:
			r.s.mu.Unlock()
			return 0, io.EOF
		}
		r.s.mu.Unlock()
		select {
		case <-r.more:
		case <-st.ctx.Done():
		}
	}
}

// passedOver says whether sound was thrown away since it was last asked: what
// comes next does not join what came before.
func (st *sharedStream) passedOver() bool {
	st.r.s.mu.Lock()
	defer st.r.s.mu.Unlock()
	g := st.r.gapped
	st.r.gapped = false
	return g
}

// Wait, after the last Read, lets the watcher's sound go.
func (st *sharedStream) Wait() error {
	st.r.s.mu.Lock()
	defer st.r.s.mu.Unlock()
	if st.r.reader == st {
		st.r.reader, st.r.buf = nil, nil
	}
	return nil
}
