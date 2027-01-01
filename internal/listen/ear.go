package listen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/child"
	"lifercam/internal/config"
	"lifercam/internal/sound"
	"lifercam/internal/soundfilter"
)

// Ear listens to one camera or microphone.
type Ear struct {
	h      *Hub
	cam    Camera
	hide   func(string) string
	cancel context.CancelFunc
	read   chan struct{} // closed when the reading has ended
	once   sync.Once

	// Under h.mu.
	queue      []item
	closing    bool
	state, why string

	// The worker's alone, once the ear is in the hub's list.
	listener *sound.Listener
	gen      int  // of the model the listener is for
	lost     bool // sound was passed over: end its runs before the next

	sounds runSound // the newest sound, to keep what is heard (clips.go)

	// The reader's alone.
	filter *soundfilter.Chain // of the source's sound, nil for none
}

// Open starts listening to a camera. It does not wait for anything. hide takes
// the camera's address and password out of a text; it is used on every word
// ffmpeg says. The ear ends with ctx or Close; Close must be called either way,
// and keeps what was heard.
func (h *Hub) Open(ctx context.Context, cam Camera, hide func(string) string) *Ear {
	ctx, cancel := context.WithCancel(ctx)
	e := &Ear{h: h, cam: cam, hide: hide, cancel: cancel, read: make(chan struct{}), state: NotListening, why: WhyWaiting}
	if cam.Shared != nil {
		cam.Shared.forget()
	}
	e.sounds.open = map[string]*openRun{}
	spec, gen := h.current()
	e.listen(spec, gen)
	h.mu.Lock()
	closed := h.closed
	if !closed {
		h.ears = append(h.ears, e)
	}
	h.mu.Unlock()
	if closed {
		cancel()
		close(e.read)
		return e
	}
	go e.supervise(ctx)
	return e
}

// listen gives the ear a Listener for a model.
func (e *Ear) listen(spec Spec, gen int) {
	h := e.h
	e.gen, e.sounds.length = gen, spec.Shape.Window
	e.listener = sound.NewListener(scorer{h, spec.Shape}, sound.ListenOptions{Allow: h.o.Allow, FloorFor: h.o.FloorFor, OnWindow: func(w sound.WindowResult) {
		if h.keep != nil {
			e.sounds.window(w)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		c := h.counters(e.cam.Name)
		c.windows++
		c.took += w.Took
	}})
}

// Close stops listening to the camera. It returns once the runs still open have
// been saved. It is safe to call more than once.
func (e *Ear) Close() {
	e.once.Do(func() {
		h := e.h
		h.mu.Lock()
		e.closing = true
		known := false
		for _, x := range h.ears {
			known = known || x == e
		}
		h.mu.Unlock()
		e.cancel()
		<-e.read
		if !known {
			return
		}
		bye := make(chan struct{})
		h.push(e, item{bye: bye})
		select {
		case <-bye:
		case <-h.done:
		}
	})
}

// Health says how listening to the camera is going.
func (e *Ear) Health() Health {
	why, _ := e.h.blocked()
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	out := Health{State: e.state, Why: e.why}
	if why != "" {
		out.State, out.Why = NotListening, why
	}
	if e.cam.Mic {
		out.Why = micWhy(out.Why)
	}
	c := e.h.counters(e.cam.Name)
	out.Windows, out.Dropped = c.windows, c.dropped
	if c.windows > 0 {
		out.WindowMS = float64(c.took.Microseconds()) / 1000 / float64(c.windows)
	}
	return out
}

func (e *Ear) set(state, why string) {
	e.h.mu.Lock()
	e.state, e.why = state, why
	e.h.mu.Unlock()
}

// micWhy words a reason for a microphone.
func micWhy(why string) string {
	switch why {
	case WhyWaiting:
		return "waiting for the microphone's sound"
	case WhyNoSound:
		return "this microphone sends no sound"
	case WhyStopped:
		return "the microphone's sound stopped; trying again"
	}
	return why
}

// supervise opens the camera's sound, reads it, and opens it again when it
// stops.
func (e *Ear) supervise(ctx context.Context) {
	defer close(e.read)
	o := &e.h.o
	backoff := o.BackoffMin
	noun := "camera" // what the log calls the source
	if e.cam.Mic {
		noun = "microphone"
	}
	silent := 0 // openings in a row that gave no sound at all until they were cut short
	for ctx.Err() == nil {
		why, changed := e.h.blocked()
		if why != "" {
			e.set(NotListening, why)
			pause(ctx, changed, o.Recheck, nil)
			continue
		}
		e.set(NotListening, WhyWaiting)
		o.Log.Debug("the "+noun+"'s sound is being opened", noun, e.cam.Name)
		started := time.Now()
		var again <-chan struct{} // the watcher starting anew may bring sound
		if e.cam.Shared != nil {
			again = e.cam.Shared.sound()
		}
		err := e.session(ctx)
		e.h.push(e, item{gap: true})
		if ctx.Err() != nil {
			return
		}
		why, changed = e.h.blocked()
		if why != "" || errors.Is(err, errMoved) {
			continue // stopped on purpose
		}
		if errors.Is(err, errSilent) {
			silent++
		} else {
			silent = 0
		}
		// A camera may announce a sound track and send nothing on it (its
		// microphone is switched off): after two such openings it is treated
		// as a camera with no sound, and not opened again every minute.
		if errors.Is(err, ErrNoSound) || silent >= 2 {
			e.set(NoSound, WhyNoSound)
			o.Log.Info("this "+noun+" sends no sound", noun, e.cam.Name, "askingAgainIn", o.NoSoundWait.String())
			pause(ctx, changed, o.NoSoundWait, again)
			continue
		}
		e.set(NotListening, WhyStopped)
		if time.Since(started) > time.Minute {
			backoff = o.BackoffMin
		}
		text := "the stream ended"
		if err != nil {
			text = e.hide(err.Error())
		}
		o.Log.Warn("the "+noun+"'s sound stopped; it will be opened again", noun, e.cam.Name, "after", time.Since(started).Round(time.Second), "error", text)
		pause(ctx, nil, backoff, nil)
		backoff = min(backoff*2, o.BackoffMax)
	}
}

// pause waits for d, or until ctx ends or changed or also closes.
func pause(ctx context.Context, changed <-chan struct{}, d time.Duration, also <-chan struct{}) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-changed:
	case <-also:
	case <-t.C:
	}
}

// session opens the sound once and reads it to its end. It is cut short when
// listening is switched off, and when no sound comes for Stall.
func (e *Ear) session(ctx context.Context) error {
	o := &e.h.o
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watched := make(chan struct{})
	defer func() { cancel(); <-watched }()
	// An ear with a connection of its own lets it go once the watcher has the
	// sound again.
	moved := make(chan (<-chan struct{}), 1) // closed when that sound comes
	var back atomic.Bool
	go func() {
		defer close(watched)
		var shared <-chan struct{}
		for {
			why, changed := e.h.blocked()
			if why != "" {
				cancel()
				return
			}
			select {
			case <-changed:
			case shared = <-moved: // the ear has a connection of its own from here
			case <-shared:
				back.Store(true)
				cancel()
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	var s Stream
	var err error
	if e.cam.Shared == nil {
		s, err = o.Open(ctx, e.cam)
	} else if s, err = e.cam.Shared.open(ctx); errors.Is(err, errAlone) {
		moved <- e.cam.Shared.sound()
		s, err = o.Open(ctx, e.cam)
	}
	if err != nil {
		return err
	}
	var got, stalled atomic.Bool
	stall := time.AfterFunc(o.Stall, func() { stalled.Store(true); cancel() })
	defer stall.Stop()
	e.readFrom(s, func() { got.Store(true); stall.Reset(o.Stall) })
	err = s.Wait()
	if back.Load() {
		return errMoved
	}
	if stalled.Load() && !got.Load() {
		return errSilent
	}
	return err
}

// errMoved ends an ear's own connection: the watcher gives the sound again.
var errMoved = errors.New("the sound comes with the pictures again")

// errSilent says an opening was cut short without one sample having come.
var errSilent = errors.New("the camera sent no sound at all")

// readFrom cuts the stream's PCM into hops (the new sound of one window of the
// model in use) and queues each with the time its
// last sample was read, until the stream ends. A pause longer than GapAfter is
// a gap: what was read before it is not joined to what comes after.
func (e *Ear) readFrom(r io.Reader, heard func()) {
	o := &e.h.o
	buf := make([]byte, 6400) // a tenth of a second
	pcm := make([]byte, 0, 2*sound.Hop+len(buf))
	var last time.Time
	gap := false
	if o.Keep != nil {
		e.sounds.ring.cutHere() // what was read before is another stream's
	}
	e.filter.Reset()
	var whole wholeSamples // for the page's listeners
	missed, _ := r.(interface{ passedOver() bool })
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if missed != nil && missed.passedOver() {
				pcm, gap = pcm[:0], true
				e.filter.Reset()
				if o.Keep != nil {
					e.sounds.ring.cutHere()
				}
			}
			e.h.publish(e.cam.Name, whole.take(buf[:n]), true)
			now := time.Now()
			heard()
			switch {
			case last.IsZero():
				e.set(Listening, "")
			case now.Sub(last) > o.GapAfter:
				pcm, gap = pcm[:0], true
				e.filter.Reset()
				if o.Keep != nil {
					e.sounds.ring.cutHere()
				}
			}
			last = now
			pcm = append(pcm, buf[:n]...)
			for hopBytes := 2 * int(e.h.hop.Load()); len(pcm) >= hopBytes; {
				// The samples left over were read after this hop's last one.
				after := time.Duration((len(pcm)-hopBytes)/2) * time.Second / sound.SampleRate
				var end int64
				if o.Keep != nil {
					end = e.sounds.ring.add(pcm[:hopBytes])
				}
				// The model hears the sound through the source's filter; what is kept
				// of a heard bird is the sound as it came.
				if f := e.h.filterOf(e.cam.Name); f != e.filter.Settings() {
					e.filter = soundfilter.New(f)
				}
				samples := sound.FromPCM16(make([]float32, 0, hopBytes/2), pcm[:hopBytes])
				e.filter.Apply(samples)
				e.h.push(e, item{samples: samples, at: now.Add(-after), gap: gap, end: end})
				gap = false
				pcm = pcm[:copy(pcm, pcm[hopBytes:])]
			}
		}
		if err != nil {
			if gap {
				e.h.push(e, item{gap: true})
			}
			return
		}
	}
}

// ---- ffmpeg ----

// ErrNoSound says the camera's stream has no sound track.
var ErrNoSound = errors.New("the stream has no sound track")

// Stream is one opening of a camera's sound: 32 kHz mono 16-bit little-endian
// PCM. It ends when the context it was opened with does.
type Stream interface {
	io.Reader
	// Wait, after the last Read, says why the stream ended.
	Wait() error
}

// ffmpegArgs are ffmpeg's arguments for a source: only the first sound track,
// decoded and resampled as docs/sound.md says, to standard output. An address
// "alsa:<device>" is a microphone on this computer.
func ffmpegArgs(cam Camera) []string {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	input := cam.URL
	if device, ok := strings.CutPrefix(cam.URL, config.ALSAPrefix); ok {
		input = device
		args = append(args, "-f", "alsa")
	} else if strings.HasPrefix(strings.ToLower(cam.URL), "rtsp") {
		transport := cam.Transport
		if transport == "" {
			transport = "tcp"
		}
		args = append(args, "-rtsp_transport", transport, "-timeout", "10000000")
	}
	return append(args, "-i", input, "-map", "0:a:0", "-vn",
		"-af", "aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono",
		"-f", "s16le", "-flush_packets", "1", "pipe:1")
}

// tail keeps the last few thousand bytes written to it: ffmpeg runs for days,
// and may have much to say about a bad stream.
type tail struct{ b []byte }

const tailKeep = 4096

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > tailKeep {
		t.b = t.b[:copy(t.b, t.b[len(t.b)-tailKeep:])]
	}
	return len(p), nil
}

type ffmpegStream struct {
	io.Reader
	cmd  *exec.Cmd
	said *tail
}

func (s *ffmpegStream) Wait() error {
	err := s.cmd.Wait()
	text := strings.TrimSpace(string(s.said.b))
	if strings.Contains(text, "matches no streams") {
		return ErrNoSound
	}
	if err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, text)
	}
	if text != "" {
		return errors.New("ffmpeg: " + text)
	}
	return nil
}

func ffmpegOpener(ffmpeg string) func(context.Context, Camera) (Stream, error) {
	return func(ctx context.Context, cam Camera) (Stream, error) {
		cmd := exec.CommandContext(ctx, ffmpeg, ffmpegArgs(cam)...)
		child.Tie(cmd)
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 3 * time.Second
		said := &tail{}
		cmd.Stderr = said
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("ffmpeg did not start: %w", err)
		}
		return &ffmpegStream{Reader: out, cmd: cmd, said: said}, nil
	}
}
