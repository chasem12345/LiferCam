package listen

// A person listening to a source from the page. The sound is the one the
// source's ear reads already, handed on as it arrives and before any filter:
// no second connection is made. A source no ear is reading (listening is
// switched off, the model files are missing) is opened for as long as somebody
// listens, and let go a few seconds after the last one leaves.
//
// Nothing here ever makes an ear or the watcher wait: a listener that is
// behind loses sound. No word ffmpeg says is logged or passed on from here, so
// no address or password gets out.

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/sound"
)

const (
	// maxViewers is how many may listen to one source at a time.
	maxViewers = 2
	// viewerWaiting is how many pieces of sound (a tenth of a second or less
	// each) wait for a viewer.
	viewerWaiting = 100
	// recentRuns is how many heard runs of a source are remembered for the page.
	recentRuns = 30
)

// ErrViewers says that as many are listening to the source as may.
var ErrViewers = errors.New("two are listening to this already")

var errClosed = errors.New("listening has ended")

// tap is one source as far as the page's listeners are concerned. All of it is
// under h.tapMu.
type tap struct {
	viewers []*Viewer
	cam     Camera
	earAt   time.Time          // when an ear last read sound
	cancel  context.CancelFunc // of the goroutine that looks after the viewers
	leave   *time.Timer        // ends it, once the last viewer has left
}

func (h *Hub) tapOf(name string) *tap {
	t := h.taps[name]
	if t == nil {
		t = &tap{}
		h.taps[name] = t
	}
	return t
}

// wholeSamples cuts a stream of 16-bit PCM at whole samples.
type wholeSamples struct {
	odd  byte
	have bool
}

// take returns what of p, with what was left over, makes whole samples. It is
// a copy.
func (w *wholeSamples) take(p []byte) []byte {
	out := make([]byte, 0, len(p)+1)
	if w.have {
		out = append(out, w.odd)
	}
	out = append(out, p...)
	if w.have = len(out)%2 == 1; w.have {
		w.odd, out = out[len(out)-1], out[:len(out)-1]
	}
	return out
}

// publish hands sound to the viewers of a source: from its ear, or else from
// the stream opened for them, which is not listened to while an ear reads. It
// never waits.
func (h *Hub) publish(name string, pcm []byte, fromEar bool) {
	h.tapMu.Lock()
	defer h.tapMu.Unlock()
	t := h.tapOf(name)
	if fromEar {
		t.earAt = time.Now()
	} else if h.earHears(t) {
		return
	}
	if len(pcm) == 0 {
		return
	}
	for _, v := range t.viewers {
		select {
		case v.ch <- pcm: // nobody changes it
		default: // this viewer is behind
		}
	}
}

// earHears says whether an ear has read the source's sound lately. The caller
// holds tapMu.
func (h *Hub) earHears(t *tap) bool {
	return !t.earAt.IsZero() && time.Since(t.earAt) < min(h.o.GapAfter, 3*time.Second)
}

// Viewer is one listener to a source: 32 kHz mono 16-bit little-endian PCM as
// it arrives. Read gives whole samples.
type Viewer struct {
	h    *Hub
	name string
	ctx  context.Context
	ch   chan []byte
	done chan struct{}
	rest []byte
}

// Watch starts listening to a source for a person. cam says how to open it
// when no ear does; its Shared is not used, because that sound is the ear's.
// The Viewer ends with ctx or Close, and Close must be called either way.
func (h *Hub) Watch(ctx context.Context, cam Camera) (io.ReadCloser, error) {
	cam.Shared = nil
	h.tapMu.Lock()
	defer h.tapMu.Unlock()
	if h.viewersEnded {
		return nil, errClosed
	}
	t := h.tapOf(cam.Name)
	if len(t.viewers) >= maxViewers {
		return nil, ErrViewers
	}
	v := &Viewer{h: h, name: cam.Name, ctx: ctx, ch: make(chan []byte, viewerWaiting), done: make(chan struct{})}
	t.viewers = append(t.viewers, v)
	if t.leave != nil {
		t.leave.Stop()
		t.leave = nil
	}
	if t.cancel != nil && t.cam != cam { // the source's settings have changed
		t.cancel()
		t.cancel = nil
	}
	if t.cancel == nil {
		var feed context.Context
		feed, t.cancel = context.WithCancel(context.Background())
		t.cam = cam
		h.feeders.Add(1)
		go h.feed(feed, cam)
	}
	return v, nil
}

// Read gives the next sound and waits for it.
func (v *Viewer) Read(p []byte) (int, error) {
	if len(v.rest) == 0 {
		select {
		case v.rest = <-v.ch:
		case <-v.done:
			return 0, io.EOF
		case <-v.ctx.Done():
			return 0, io.EOF
		}
	}
	n := copy(p, v.rest)
	if n > 1 {
		n &^= 1
	}
	v.rest = v.rest[n:]
	return n, nil
}

// Close stops listening. It is safe to call more than once.
func (v *Viewer) Close() error {
	h := v.h
	h.tapMu.Lock()
	defer h.tapMu.Unlock()
	t := h.taps[v.name]
	i := -1
	if t != nil {
		i = slices.Index(t.viewers, v)
	}
	if i < 0 {
		return nil
	}
	t.viewers = slices.Delete(t.viewers, i, i+1)
	close(v.done)
	if len(t.viewers) == 0 && t.cancel != nil {
		t.leave = time.AfterFunc(h.o.Linger, func() {
			h.tapMu.Lock()
			defer h.tapMu.Unlock()
			if len(t.viewers) == 0 && t.cancel != nil {
				t.cancel()
				t.cancel, t.leave = nil, nil
			}
		})
	}
	return nil
}

// EndViewers ends every listener and the streams opened for them, and lets no
// new one in: for when the program is ending.
func (h *Hub) EndViewers() {
	h.tapMu.Lock()
	h.viewersEnded = true
	for _, t := range h.taps {
		for _, v := range t.viewers {
			close(v.done)
		}
		t.viewers = nil
		if t.cancel != nil {
			t.cancel()
			t.cancel = nil
		}
	}
	h.tapMu.Unlock()
	h.feeders.Wait()
}

// expected says whether an ear is on its way to reading the source, so that it
// is not opened a second time.
func (h *Hub) expected(name string) bool {
	if why, _ := h.blocked(); why != "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.ears, func(e *Ear) bool { return e.cam.Name == name && !e.closing && e.state != NoSound })
}

// feed opens the source for its viewers whenever no ear reads it, until ctx
// ends.
func (h *Hub) feed(ctx context.Context, cam Camera) {
	defer h.feeders.Done()
	heard := func() bool {
		h.tapMu.Lock()
		defer h.tapMu.Unlock()
		return h.earHears(h.tapOf(cam.Name))
	}
	look := min(h.o.Linger, 200*time.Millisecond)
	since := time.Now() // since when no ear has read
	for ctx.Err() == nil {
		switch {
		case heard():
			since = time.Now()
			pause(ctx, nil, look, nil)
		case h.expected(cam.Name) && time.Since(since) < h.o.ViewGrace:
			pause(ctx, nil, look, nil)
		default:
			h.own(ctx, cam, heard, look)
			pause(ctx, nil, h.o.BackoffMin, nil)
		}
	}
}

// own reads a stream of the source for the viewers until it ends, an ear reads
// the source again, nothing comes for Stall, or ctx ends.
func (h *Hub) own(ctx context.Context, cam Camera, heard func() bool, look time.Duration) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s, err := h.o.Open(ctx, cam)
	if err != nil {
		h.o.Log.Warn("the sound could not be opened for the page", "source", cam.Name)
		return
	}
	stall := time.AfterFunc(h.o.Stall, cancel)
	defer stall.Stop()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		tick := time.NewTicker(look)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if heard() {
					cancel()
				}
			}
		}
	}()
	var whole wholeSamples
	buf := make([]byte, 6400)
	for {
		n, err := s.Read(buf)
		if n > 0 {
			stall.Reset(h.o.Stall)
			h.publish(cam.Name, whole.take(buf[:n]), false)
		}
		if err != nil {
			break
		}
	}
	cancel()
	<-watched
	s.Wait() //nolint:errcheck // what it says may hold the address
}

// SetFilters replaces the filter of every source, by name; a source left out
// has none. It takes effect on the next piece of sound each ear hands over.
func (h *Hub) SetFilters(f map[string]config.SoundFilter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.filters = map[string]config.SoundFilter{}
	for name, s := range f {
		h.filters[name] = s
	}
}

func (h *Hub) filterOf(name string) config.SoundFilter {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.filters[name]
}

// remember keeps the newest runs of a source that count.
func (h *Hub) remember(name string, runs []sound.Run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := h.recent[name]
	for _, r := range runs {
		if !r.Held && !r.Start.IsZero() {
			kept = append(kept, r)
		}
	}
	if len(kept) > recentRuns {
		kept = slices.Delete(kept, 0, len(kept)-recentRuns)
	}
	h.recent[name] = kept
}

// Recent is the newest runs heard on a source since the program started, in
// the order they were saved. A run is there once it has ended.
func (h *Hub) Recent(name string) []sound.Run {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.recent[name])
}
