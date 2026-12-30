package listen

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/sound"
)

// fakeModel hears a wren in every window whose newest sample is loud.
type fakeModel struct {
	closed *atomic.Int64
	gate   chan struct{} // when set, a window waits for it
}

func (m fakeModel) Window(_ context.Context, s []float32) ([]sound.Score, error) {
	if m.gate != nil {
		<-m.gate
	}
	p := 0.01
	if s[len(s)-1] > 0.25 {
		p = 0.9
	}
	return []sound.Score{{ID: "wren", P: p}}, nil
}

func (m fakeModel) Close() { m.closed.Add(1) }

// fakeStream is one opening of a camera's sound, sent by the test.
type fakeStream struct {
	ctx  context.Context
	ch   chan []byte
	rest []byte
	err  error
}

func (s *fakeStream) Read(p []byte) (int, error) {
	if len(s.rest) == 0 {
		select {
		case b, ok := <-s.ch:
			if !ok {
				return 0, io.EOF
			}
			s.rest = b
		case <-s.ctx.Done():
			return 0, io.EOF
		}
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

func (s *fakeStream) Wait() error { return s.err }

type rig struct {
	t       *testing.T
	h       *Hub
	streams chan *fakeStream
	opens   atomic.Int64
	loads   atomic.Int64
	closed  atomic.Int64
	gate    chan struct{}
	logs    lockedBuffer

	mu      sync.Mutex
	saved   []sound.Run
	openErr error // what Wait says of the next streams
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func soundFiles(t *testing.T, dir string) {
	t.Helper()
	for _, f := range []string{sound.BackboneFile, sound.HeadFile, sound.LabelFile} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func newRig(t *testing.T, tune func(*Options)) *rig {
	t.Helper()
	r := &rig{t: t, streams: make(chan *fakeStream, 64)}
	dir := t.TempDir()
	soundFiles(t, dir)
	o := Options{Dir: dir, On: true,
		Load: func(string) (Model, error) {
			r.loads.Add(1)
			return fakeModel{closed: &r.closed, gate: r.gate}, nil
		},
		Open: func(ctx context.Context, _ Camera) (Stream, error) {
			r.opens.Add(1)
			r.mu.Lock()
			defer r.mu.Unlock()
			s := &fakeStream{ctx: ctx, ch: make(chan []byte), err: r.openErr}
			if r.openErr != nil {
				close(s.ch)
			}
			r.streams <- s
			return s, nil
		},
		Save: func(_ string, runs []sound.Run) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.saved = append(r.saved, runs...)
			return nil
		},
		Log:        slog.New(slog.NewTextHandler(&r.logs, nil)),
		BackoffMin: 5 * time.Millisecond, BackoffMax: 10 * time.Millisecond,
		GapAfter: time.Second, Stall: time.Minute, Recheck: 10 * time.Millisecond,
		NoSoundWait: time.Hour, Idle: 50 * time.Millisecond,
	}
	if tune != nil {
		tune(&o)
	}
	r.h = New(o)
	t.Cleanup(r.h.Close)
	return r
}

func (r *rig) open() *Ear {
	return r.h.Open(context.Background(), Camera{Name: "feeder", URL: "rtsp://admin:s3cret@10.0.0.9/sub"},
		func(s string) string { return strings.ReplaceAll(s, "s3cret", "***") })
}

func (r *rig) next() *fakeStream {
	r.t.Helper()
	select {
	case s := <-r.streams:
		return s
	case <-time.After(5 * time.Second):
		r.t.Fatal("the camera's sound was never opened")
		return nil
	}
}

func (r *rig) runs() []sound.Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.saved)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("it never came to be that " + what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// hopBytes is one hop of Perch's sound as 16-bit samples.
const hopBytes = 2 * sound.Hop

// hops is n hops of 2.5 s, loud (a bird) or silent.
func hops(n int, bird bool) []byte {
	b := make([]byte, n*hopBytes)
	if bird {
		for i := 1; i < len(b); i += 2 {
			b[i] = 0x40 // 0.5
		}
	}
	return b
}

// send hands a stream sound and returns once it has been read, or once the
// stream has been closed.
func send(s *fakeStream, b []byte) {
	// The nil is taken only when b has been read to its end.
	for _, x := range [][]byte{b, nil} {
		select {
		case s.ch <- x:
		case <-s.ctx.Done():
			return
		}
	}
}

func TestSoundIsScoredAndARunGetsTheTimeItWasRead(t *testing.T) {
	r := newRig(t, nil)
	e := r.open()
	s := r.next()
	before := time.Now()
	send(s, hops(4, true))
	eventually(t, "three windows are scored", func() bool { return e.Health().Windows == 3 })
	send(s, hops(1, false))
	eventually(t, "the run is saved", func() bool { return len(r.runs()) == 1 })
	run := r.runs()[0]
	// Windows at 0, 2.5 and 5 s, of 5 s each: the run is 10 s, and the window
	// without the bird ends it.
	if run.ID != "wren" || run.From != 0 || run.To != 10*time.Second {
		t.Fatalf("run %+v", run)
	}
	// The sound came all at once here, not as it was made. Each window is timed
	// back from when its last sound was read: the run started one window before
	// its first was read, and ended when its last was.
	if d := before.Sub(run.Start); d < 4*time.Second || d > 6*time.Second {
		t.Errorf("the run started %v before the sound was sent, want about 5 s", d)
	}
	if d := run.End.Sub(before); d < -time.Second || d > time.Second {
		t.Errorf("the run ended %v after the sound was sent, want at once", d)
	}
	if h := e.Health(); h.State != Listening || h.Dropped != 0 {
		t.Errorf("health %+v", h)
	}
	if r.loads.Load() != 1 {
		t.Errorf("the model was loaded %d times", r.loads.Load())
	}
}

func TestAPauseInTheSoundEndsTheRun(t *testing.T) {
	r := newRig(t, func(o *Options) { o.GapAfter = 100 * time.Millisecond })
	r.open()
	s := r.next()
	send(s, hops(2, true))
	time.Sleep(300 * time.Millisecond)
	send(s, hops(2, true))
	eventually(t, "the run before the pause is saved", func() bool { return len(r.runs()) == 1 })
	close(s.ch)
	eventually(t, "the run after it is saved", func() bool { return len(r.runs()) == 2 })
	for _, run := range r.runs() {
		if run.To != 5*time.Second {
			t.Errorf("a run spans the pause: %+v", run)
		}
	}
}

func TestWhenTheStreamStopsTheRunIsEndedAndTheSoundOpenedAgain(t *testing.T) {
	r := newRig(t, nil)
	e := r.open()
	s := r.next()
	s.err = errors.New("ffmpeg: rtsp://admin:s3cret@10.0.0.9/sub: Connection reset, s3cret")
	send(s, hops(3, true))
	close(s.ch)
	eventually(t, "the open run is saved", func() bool { return len(r.runs()) == 1 })
	s2 := r.next()
	send(s2, hops(2, true))
	close(s2.ch)
	eventually(t, "the next sound has its own run", func() bool { return len(r.runs()) == 2 })
	if a, b := r.runs()[0], r.runs()[1]; a.From != 0 || b.From != 0 || b.To != 5*time.Second {
		t.Errorf("runs %+v and %+v", a, b)
	}
	if text := r.logs.String(); strings.Contains(text, "s3cret") {
		t.Errorf("the password is in the log:\n%s", text)
	}
	e.Close()
}

func TestACameraWithNoSoundIsSaidSoAndNotAskedAgainSoon(t *testing.T) {
	r := newRig(t, nil)
	r.openErr = ErrNoSound
	e := r.open()
	eventually(t, "it is said to send no sound", func() bool { return e.Health().State == NoSound })
	time.Sleep(100 * time.Millisecond) // many times the backoff
	if n := r.opens.Load(); n != 1 {
		t.Errorf("a camera with no sound was asked %d times", n)
	}
	if h := e.Health(); h.Why != WhyNoSound {
		t.Errorf("why %q", h.Why)
	}
	if r.loads.Load() != 0 {
		t.Error("the model was loaded with nothing to listen to")
	}
}

func TestACameraWithNoSoundIsAskedAgainAfterTheLongWait(t *testing.T) {
	r := newRig(t, func(o *Options) { o.NoSoundWait = 20 * time.Millisecond })
	r.openErr = ErrNoSound
	r.open()
	eventually(t, "it is asked again", func() bool { return r.opens.Load() >= 3 })
}

func TestACameraThatAnnouncesSoundAndSendsNoneIsLeftAloneAfterTwoTries(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Stall = 20 * time.Millisecond })
	e := r.open()
	eventually(t, "it is said to send no sound", func() bool { return e.Health().State == NoSound })
	time.Sleep(150 * time.Millisecond) // many times the stall and the backoff
	if n := r.opens.Load(); n != 2 {
		t.Errorf("it was opened %d times, want 2", n)
	}
	if n := strings.Count(r.logs.String(), "level=WARN"); n > 1 {
		t.Errorf("%d warnings for a camera that only has its microphone off:\n%s", n, r.logs.String())
	}
}

func TestSoundThatStopsAfterItCameIsNotACameraWithoutSound(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Stall = 30 * time.Millisecond })
	e := r.open()
	for range 4 {
		send(r.next(), hops(1, false)) // some sound, then nothing until the stall
	}
	if e.Health().State == NoSound {
		t.Error("a camera whose sound keeps stopping was said to have none")
	}
}

func TestWhenTheBoxFallsBehindTheOldestWindowsGo(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Waiting = 2 })
	r.gate = make(chan struct{})
	e := r.open()
	s := r.next()
	// The worker takes the first hop, which makes no window, and the second,
	// whose window it is stuck in. Of the six that follow, two can wait.
	send(s, hops(2, true))
	eventually(t, "the worker is in the first window", func() bool {
		r.h.mu.Lock()
		defer r.h.mu.Unlock()
		return r.h.loaded && len(e.queue) == 0
	})
	send(s, hops(6, true))
	eventually(t, "four are dropped", func() bool { return e.Health().Dropped == 4 })
	r.h.mu.Lock()
	queued := len(e.queue)
	r.h.mu.Unlock()
	if queued != 2 {
		t.Errorf("%d windows wait, want 2", queued)
	}
	close(r.gate)
	close(s.ch)
	eventually(t, "both stretches are saved", func() bool { return len(r.runs()) == 2 })
	for _, run := range r.runs() {
		if run.From != 0 || run.To != 5*time.Second {
			t.Errorf("a run spans what was dropped: %+v", run)
		}
	}
}

func TestWithoutTheFilesNothingIsOpenedUntilTheyAreThere(t *testing.T) {
	var dir string
	r := newRig(t, func(o *Options) { dir = t.TempDir(); o.Dir = dir })
	e := r.open()
	time.Sleep(50 * time.Millisecond)
	if r.opens.Load() != 0 || r.loads.Load() != 0 {
		t.Fatal("it listened with no model files")
	}
	if h, st := e.Health(), r.h.Status(); h.State != NotListening || h.Why != WhyMissing || !st.Missing {
		t.Errorf("health %+v status %+v", h, st)
	}
	soundFiles(t, dir)
	r.next()
}

func TestSwitchingOffKeepsWhatWasHeardAndUnloadsTheModel(t *testing.T) {
	r := newRig(t, nil)
	e := r.open()
	s := r.next()
	send(s, hops(3, true))
	eventually(t, "two windows are scored", func() bool { return e.Health().Windows == 2 })
	r.h.SetOn(false)
	eventually(t, "the run is saved and the model unloaded", func() bool { return len(r.runs()) == 1 && r.closed.Load() == 1 })
	eventually(t, "the sound is closed", func() bool { return s.ctx.Err() != nil })
	if h, st := e.Health(), r.h.Status(); h.State != NotListening || h.Why != WhyOff || st.On || st.Loaded {
		t.Errorf("health %+v status %+v", h, st)
	}
	r.h.SetOn(true)
	s2 := r.next()
	send(s2, hops(2, true))
	eventually(t, "it listens again", func() bool { return e.Health().Windows == 3 })
	if r.loads.Load() != 2 {
		t.Errorf("loaded %d times", r.loads.Load())
	}
}

func TestClosingAnEarSavesItsOpenRunAndAnUnusedModelGoes(t *testing.T) {
	r := newRig(t, nil)
	e := r.open()
	s := r.next()
	send(s, hops(2, true))
	eventually(t, "a window is scored", func() bool { return e.Health().Windows == 1 })
	e.Close()
	if n := len(r.runs()); n != 1 {
		t.Fatalf("%d runs saved when Close returned, want 1", n)
	}
	e.Close()
	eventually(t, "the model is unloaded", func() bool { return r.closed.Load() == 1 })
	// The camera's figures carry on when it is started again.
	if got := r.open().Health().Windows; got != 1 {
		t.Errorf("windows %d after a restart", got)
	}
}

func TestClosingTheHubSavesWhatIsOpen(t *testing.T) {
	r := newRig(t, nil)
	e := r.open()
	send(r.next(), hops(2, true))
	eventually(t, "a window is scored", func() bool { return e.Health().Windows == 1 })
	r.h.Close()
	if len(r.runs()) != 1 || r.closed.Load() != 1 {
		t.Fatalf("%d runs, model closed %d times", len(r.runs()), r.closed.Load())
	}
	r.open().Close() // an ear opened too late does nothing
}

func TestASpeciesNeverRecordedHereIsLeftOutAndCounted(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Allow = func(id string) bool { return id != "wren" } })
	e := r.open()
	s := r.next()
	send(s, hops(3, true))
	eventually(t, "two windows are scored", func() bool { return e.Health().Windows == 2 })
	e.Close()
	if len(r.runs()) != 0 || r.h.Status().LeftOut != 2 {
		t.Errorf("runs %v, left out %d", r.runs(), r.h.Status().LeftOut)
	}
}

func TestASpeciesRareHereAndNotClearEnoughIsLeftOutAndCounted(t *testing.T) {
	// The fake model says "wren" at 0.9. Rare enough to need 0.95: left out.
	r := newRig(t, func(o *Options) { o.FloorFor = func(string) float64 { return 0.95 } })
	e := r.open()
	send(r.next(), hops(3, true))
	eventually(t, "two windows are scored", func() bool { return e.Health().Windows == 2 })
	e.Close()
	if len(r.runs()) != 0 || r.h.Status().LeftOut != 2 {
		t.Errorf("runs %v, left out %d", r.runs(), r.h.Status().LeftOut)
	}
	// Needing 0.85 it is heard, and nothing is counted as left out.
	r = newRig(t, func(o *Options) { o.FloorFor = func(string) float64 { return 0.85 } })
	e = r.open()
	send(r.next(), hops(3, true))
	eventually(t, "two windows are scored", func() bool { return e.Health().Windows == 2 })
	e.Close()
	if len(r.runs()) != 1 || r.h.Status().LeftOut != 0 {
		t.Errorf("runs %v, left out %d", r.runs(), r.h.Status().LeftOut)
	}
}

func TestAModelThatWillNotLoadIsSaidSo(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Load = func(string) (Model, error) { return nil, errors.New("sound: not the model expected") }
	})
	e := r.open()
	send(r.next(), hops(2, true))
	eventually(t, "it is said to be broken", func() bool { return r.h.Status().Broken })
	if h := e.Health(); h.State != NotListening || h.Why != WhyBroken {
		t.Errorf("health %+v", h)
	}
}

func TestFFmpegIsAskedForTheSoundAlone(t *testing.T) {
	got := strings.Join(ffmpegArgs(Camera{URL: "rtsp://cam/sub"}), " ")
	for _, want := range []string{"-rtsp_transport tcp", "-timeout 10000000", "-i rtsp://cam/sub -map 0:a:0 -vn",
		"-af aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono", "-f s16le"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if strings.Contains(strings.Join(ffmpegArgs(Camera{URL: "file:x.wav"}), " "), "rtsp_transport") {
		t.Error("a file was given the camera's options")
	}
}

func TestTheTailOfFFmpegsWordsIsKept(t *testing.T) {
	var s tail
	s.Write(bytes.Repeat([]byte("x"), 3*tailKeep))
	s.Write([]byte("the end"))
	if len(s.b) != tailKeep || !strings.HasSuffix(string(s.b), "the end") {
		t.Errorf("%d bytes kept", len(s.b))
	}
}
