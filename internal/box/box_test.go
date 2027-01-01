package box

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/capture"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/pipeline"
)

const (
	fw, fh = 320, 180
	fps    = 5
)

var t0 = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// fakeSource is a camera's frames, sent by the test.
type fakeSource struct {
	ch        chan *core.Frame
	done      chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	mu        sync.Mutex
	err       error
	stats     capture.Stats
}

func newSource() *fakeSource {
	return &fakeSource{ch: make(chan *core.Frame), done: make(chan struct{})}
}

func (s *fakeSource) Frames() <-chan *core.Frame { return s.ch }
func (s *fakeSource) Stats() capture.Stats       { s.mu.Lock(); defer s.mu.Unlock(); return s.stats }
func (s *fakeSource) Err() error                 { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *fakeSource) Close() error {
	s.closed.Store(true)
	s.closeOnce.Do(func() { close(s.done) })
	return nil
}

// end makes the frames stop with an error, as a camera that gave up would.
func (s *fakeSource) end(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
	close(s.ch)
}

// scriptFinder finds a bird in a frame whose finder picture starts with 1; the
// second byte says how far it has drifted.
type scriptFinder struct{}

func (scriptFinder) Find(_ context.Context, det []byte, _ float64) ([]core.Detection, error) {
	if det[0] != 1 {
		return nil, nil
	}
	x := 50 + float64(det[1])*3
	return []core.Detection{{Box: core.Box{x, 60, x + 60, 120}, Score: 0.9}}, nil
}

type robinNamer struct{}

func (robinNamer) Name(context.Context, []*image.RGBA) ([]core.Candidate, error) {
	return []core.Candidate{{ID: "robin", P: 0.95}}, nil
}

type memSink struct {
	mu      sync.Mutex
	tracks  []core.Track
	visits  []core.Visit // every save, in order
	closedV []string
}

func (s *memSink) Track(tr core.Track, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracks = append(s.tracks, tr)
	return nil
}

func (s *memSink) Visit(v core.Visit, closed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.visits = append(s.visits, v)
	if closed {
		s.closedV = append(s.closedV, v.ID)
	}
	return nil
}

func (s *memSink) trackCount() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.tracks) }
func (s *memSink) visitsClosed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.closedV)
}

// last is what a store's LastTrackID would answer.
func (s *memSink) last(camera string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, tr := range s.tracks {
		if tr.Camera == camera {
			n = max(n, tr.ID)
		}
	}
	return n
}

// lockedBuffer is a log destination safe to write from several goroutines.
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

// harness is a box wired to fakes.
type harness struct {
	t    *testing.T
	box  *Box
	sink *memSink
	logs *lockedBuffer

	mu       sync.Mutex
	sources  []*fakeSource
	opens    []time.Time
	openErr  func(n int, cam config.Camera) error // n counts from 1
	optCalls atomic.Int64
	afterIDs []int64
	frameNo  int
	opened   chan *fakeSource
}

func newHarness(t *testing.T, tune func(*Deps)) *harness {
	t.Helper()
	h := &harness{t: t, sink: &memSink{}, logs: &lockedBuffer{}, opened: make(chan *fakeSource, 64)}
	d := Deps{
		Open: func(ctx context.Context, cam config.Camera) (Frames, error) {
			h.mu.Lock()
			h.opens = append(h.opens, time.Now())
			n := len(h.opens)
			fail := h.openErr
			h.mu.Unlock()
			if fail != nil {
				if err := fail(n, cam); err != nil {
					return nil, err
				}
			}
			s := newSource()
			h.mu.Lock()
			h.sources = append(h.sources, s)
			h.mu.Unlock()
			h.opened <- s
			return s, nil
		},
		Options: func(cam config.Camera) (pipeline.Options, error) {
			h.optCalls.Add(1)
			return pipeline.Options{AlwaysFind: true, FirstMin: -1}, nil
		},
		LastTrackID: func(camera string) (int64, error) { return h.sink.last(camera), nil },
		Finder:      scriptFinder{},
		Namer:       robinNamer{},
		Sink:        h.sink,
		Log:         slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		BackoffMin:  5 * time.Millisecond, BackoffMax: 20 * time.Millisecond,
		HealthyAfter: 50 * time.Millisecond, StaleAfter: 150 * time.Millisecond, RebuildAfter: time.Hour,
	}
	if tune != nil {
		tune(&d)
	}
	h.box = New(d)
	t.Cleanup(h.box.Close)
	return h
}

func (h *harness) attempts() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.opens) }

// next waits for the box to open a camera and returns what it opened.
func (h *harness) next() *fakeSource {
	h.t.Helper()
	select {
	case s := <-h.opened:
		return s
	case <-time.After(5 * time.Second):
		h.t.Fatal("the box never opened the camera")
		return nil
	}
}

// send gives a source n frames in the camera's time, which carries on from
// frame to frame across sources. With bird, the finder sees one.
func (h *harness) send(s *fakeSource, n int, bird bool) {
	h.t.Helper()
	for i := 0; i < n; i++ {
		h.mu.Lock()
		idx := h.frameNo
		h.frameNo++
		h.mu.Unlock()
		f := &core.Frame{Camera: "feeder", Index: int64(idx), Time: t0.Add(time.Duration(idx) * time.Second / fps),
			W: fw, H: fh, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3), Scale: 1}
		for p := range f.RGB {
			f.RGB[p] = 90
		}
		if bird {
			f.Det[0], f.Det[1] = 1, byte(i%80)
		}
		select {
		case s.ch <- f:
		case <-time.After(5 * time.Second):
			h.t.Fatal("the box does not take frames")
		}
	}
}

// sighting is a bird that stays 4 s and then leaves for 3 s, long enough for
// the tracker to end it.
func (h *harness) sighting(s *fakeSource) {
	h.send(s, 20, true)
	h.send(s, 15, false)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (h *harness) health(name string) Health {
	for _, x := range h.box.Health() {
		if x.Name == name {
			return x
		}
	}
	h.t.Fatalf("no camera %s in the health list", name)
	return Health{}
}

var feeder = config.Camera{Name: "feeder", URL: "rtsp://birdwatcher:secret@host/x", FPS: 5, Transport: "tcp"}

func TestACameraThatIsOffIsTriedAgain(t *testing.T) {
	h := newHarness(t, nil)
	h.openErr = func(n int, _ config.Camera) error {
		if n <= 3 {
			return errors.New("dial tcp: connection refused")
		}
		return nil
	}
	h.box.Apply([]config.Camera{feeder})
	// Off for the first three tries: it says so, and the box stays alive.
	eventually(t, "the camera has been tried and failed", func() bool { return h.health("feeder").Restarts >= 1 })
	if got := h.health("feeder"); got.State == Watching {
		t.Errorf("the camera is off but the state is %q", got.State)
	}
	src := h.next()
	h.send(src, 3, false)
	eventually(t, "the camera is watching", func() bool { return h.health("feeder").State == Watching })
	got := h.health("feeder")
	if got.Restarts != 3 || got.Failure != "the camera does not answer" || got.LastFrame.IsZero() {
		t.Errorf("health after coming back: %+v", got)
	}
}

func TestTheWaitDoublesUpToTheCapAndStartsOverAfterAGoodSpell(t *testing.T) {
	h := newHarness(t, func(d *Deps) {
		d.BackoffMin, d.BackoffMax, d.HealthyAfter = 20*time.Millisecond, 80*time.Millisecond, 40*time.Millisecond
	})
	h.openErr = func(n int, _ config.Camera) error {
		if n <= 4 {
			return errors.New("no route to host")
		}
		return nil
	}
	h.box.Apply([]config.Camera{feeder})
	src := h.next()
	// Four failed tries waited 20, 40, 80 (the cap) and 80 ms.
	h.mu.Lock()
	opens := append([]time.Time(nil), h.opens...)
	h.mu.Unlock()
	want := []time.Duration{20, 40, 80, 80}
	for i, w := range want {
		if gap := opens[i+1].Sub(opens[i]); gap < w*time.Millisecond-2*time.Millisecond {
			t.Errorf("wait %d was %v, want at least %v", i+1, gap, w*time.Millisecond)
		}
	}
	// Frames for longer than HealthyAfter, then the camera drops: the next wait
	// is the shortest again, not the capped 80 ms.
	for i := 0; i < 8; i++ {
		h.send(src, 1, false)
		time.Sleep(10 * time.Millisecond)
	}
	ended := time.Now()
	src.end(errors.New("the stream stopped"))
	h.next()
	h.mu.Lock()
	reopened := h.opens[len(h.opens)-1]
	h.mu.Unlock()
	if gap := reopened.Sub(ended); gap > 70*time.Millisecond {
		t.Errorf("after a good spell the camera was tried again after %v, want about 20 ms", gap)
	}
}

func TestApplyStartsStopsAndRestartsOnlyWhatChanged(t *testing.T) {
	h := newHarness(t, nil)
	yard := config.Camera{Name: "yard", URL: "rtsp://10.0.0.6/s1", FPS: 5}
	h.box.Apply([]config.Camera{feeder, yard})
	a, b := h.next(), h.next()
	if got := h.box.Health(); len(got) != 2 || got[0].Name != "feeder" || got[1].Name != "yard" {
		t.Fatalf("health: %+v", got)
	}

	// The same list again does nothing.
	h.box.Apply([]config.Camera{feeder, yard})
	time.Sleep(30 * time.Millisecond)
	if n := h.attempts(); n != 2 || a.closed.Load() || b.closed.Load() {
		t.Errorf("the same list opened %d cameras in all, closed: %v %v", n, a.closed.Load(), b.closed.Load())
	}

	// A changed setting restarts that camera alone.
	changed := feeder
	changed.FPS = 2
	h.box.Apply([]config.Camera{changed, yard})
	h.next()
	if !a.closed.Load() && !b.closed.Load() {
		t.Error("no camera was closed by a changed setting")
	}
	if n := h.attempts(); n != 3 {
		t.Errorf("%d opens after one setting changed, want 3", n)
	}

	// A camera left out is stopped; the order follows the list.
	h.box.Apply([]config.Camera{yard})
	if got := h.box.Health(); len(got) != 1 || got[0].Name != "yard" {
		t.Errorf("health after removing the feeder: %+v", got)
	}
	h.mu.Lock()
	srcs := append([]*fakeSource(nil), h.sources...)
	h.mu.Unlock()
	if !srcs[2].closed.Load() {
		t.Error("the removed camera's source was not closed")
	}
	if st := h.box.Status(); len(st) != 1 || st[0].Camera != "yard" {
		t.Errorf("status: %+v", st)
	}
	h.box.Apply(nil)
	if len(h.box.Health()) != 0 {
		t.Error("the list is not empty after Apply(nil)")
	}
}

func TestACameraOffAtStartDoesNotStopTheOthers(t *testing.T) {
	h := newHarness(t, nil)
	h.openErr = func(_ int, cam config.Camera) error {
		if cam.Name == "feeder" {
			return errors.New("connection refused")
		}
		return nil
	}
	yard := config.Camera{Name: "yard", URL: "rtsp://10.0.0.6/s1"}
	h.box.Apply([]config.Camera{feeder, yard})
	src := h.next()
	h.send(src, 3, false)
	eventually(t, "the yard is watching", func() bool { return h.health("yard").State == Watching })
	// The feeder's failed start may be told a moment after the yard is up.
	eventually(t, "the feeder's failure is told", func() bool { return h.health("feeder").Failure != "" })
	if got := h.health("feeder"); got.State == Watching || got.Failure == "" {
		t.Errorf("feeder: %+v", got)
	}
}

func TestABriefDropKeepsThePipelineAndTheVisit(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{feeder})
	a := h.next()
	h.send(a, 12, true)
	a.end(errors.New("the stream stopped"))
	b := h.next()
	h.send(b, 8, true) // the same bird, the picture back a moment later
	h.send(b, 15, false)
	eventually(t, "the sighting is saved", func() bool { return h.sink.trackCount() == 1 })
	if n := h.optCalls.Load(); n != 1 {
		t.Errorf("the pipeline was built %d times, want once across the drop", n)
	}
	eventually(t, "all 35 frames are counted", func() bool { st := h.box.Status(); return len(st) == 1 && st[0].Frames == 35 })
	if st := h.box.Status(); len(st) != 1 || st[0].Frames != 35 {
		t.Errorf("status: %+v, want 35 frames in one run of the pipeline", st)
	}
	h.box.Close()
	if h.sink.trackCount() != 1 || h.sink.visitsClosed() != 1 {
		t.Errorf("%d sightings and %d closed visits, want 1 and 1", h.sink.trackCount(), h.sink.visitsClosed())
	}
	if got := h.health("feeder"); got.State != Stopped || got.Restarts < 1 {
		t.Errorf("health after close: %+v", got)
	}
}

// ids checks that no track number and no visit number was used twice, and
// that the numbers of one camera never go back.
func (h *harness) ids(wantTracks int) {
	h.t.Helper()
	h.sink.mu.Lock()
	defer h.sink.mu.Unlock()
	seen := map[int64]bool{}
	for _, tr := range h.sink.tracks {
		if seen[tr.ID] {
			h.t.Errorf("track number %d was used twice (%d sightings)", tr.ID, len(h.sink.tracks))
		}
		seen[tr.ID] = true
	}
	if len(h.sink.tracks) != wantTracks {
		h.t.Errorf("%d sightings, want %d", len(h.sink.tracks), wantTracks)
	}
	closed := map[string]bool{}
	for _, id := range h.sink.closedV {
		if closed[id] {
			h.t.Errorf("visit %s was closed twice: a later visit took its number", id)
		}
		closed[id] = true
	}
	if len(closed) != wantTracks {
		h.t.Errorf("%d visits, want %d", len(closed), wantTracks)
	}
}

func TestRestartingACameraInTheSameRunNeverReusesATrackOrVisitNumber(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{feeder})
	h.sighting(h.next())
	eventually(t, "the first sighting is saved", func() bool { return h.sink.trackCount() == 1 })

	// The settings change: the old pipeline ends, a new one starts, and the new
	// tracker would number from 1 again if it were not told.
	changed := feeder
	changed.FPS = 4
	h.box.Apply([]config.Camera{changed})
	h.sighting(h.next())
	eventually(t, "the second sighting is saved", func() bool { return h.sink.trackCount() == 2 })

	changed.FPS = 3
	h.box.Apply([]config.Camera{changed})
	h.sighting(h.next())
	h.box.Close()
	h.ids(3)
	if got := h.sink.last("feeder"); got != 3 {
		t.Errorf("the highest track number is %d, want 3", got)
	}
}

func TestANumberCarriesOnEvenWhenTheStoreCannotSayWhereItWas(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.LastTrackID = nil })
	h.box.Apply([]config.Camera{feeder})
	h.sighting(h.next())
	eventually(t, "the first sighting is saved", func() bool { return h.sink.trackCount() == 1 })
	changed := feeder
	changed.FPS = 4
	h.box.Apply([]config.Camera{changed})
	h.sighting(h.next())
	h.box.Close()
	h.ids(2)
}

func TestALongOutageBuildsThePipelineAgainAndCarriesOnTheNumbers(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.RebuildAfter = 40 * time.Millisecond })
	var offFrom atomic.Int64
	h.openErr = func(n int, _ config.Camera) error {
		// The camera is off for 150 ms after its first picture stops.
		if from := offFrom.Load(); from != 0 && time.Now().UnixNano() < from+int64(150*time.Millisecond) {
			return errors.New("connection refused")
		}
		return nil
	}
	h.box.Apply([]config.Camera{feeder})
	a := h.next()
	h.sighting(a)
	eventually(t, "the first sighting is saved", func() bool { return h.sink.trackCount() == 1 })
	offFrom.Store(time.Now().UnixNano())
	a.end(errors.New("the stream stopped"))
	b := h.next()
	h.sighting(b)
	eventually(t, "the second sighting is saved", func() bool { return h.sink.trackCount() == 2 })
	if n := h.optCalls.Load(); n != 2 {
		t.Errorf("the pipeline was built %d times, want 2 (once, and again after the long outage)", n)
	}
	h.box.Close()
	h.ids(2)
}

func TestAFailingOpenLeavesNoAddressOrPasswordInHealthOrTheLog(t *testing.T) {
	h := newHarness(t, nil)
	var n atomic.Int64
	h.openErr = func(_ int, cam config.Camera) error {
		// The first message holds the address, the second only its pieces.
		if n.Add(1)%2 == 1 {
			return fmt.Errorf("could not open rtsp://birdwatcher:secret@host/x: connection refused")
		}
		return fmt.Errorf("401 Unauthorized for birdwatcher with password secret on %s", "rtsp://birdwatcher:secret@host/x?x=1")
	}
	cam := feeder
	cam.LargeURL = "rtsp://birdwatcher:secret@host/big"
	h.box.Apply([]config.Camera{cam})
	eventually(t, "several tries have failed", func() bool { return h.health("feeder").Restarts >= 4 })

	raw, err := json.Marshal(h.box.Health())
	if err != nil {
		t.Fatal(err)
	}
	st, _ := json.Marshal(h.box.Status())
	for name, text := range map[string]string{"health": string(raw), "status": string(st), "log": h.logs.String()} {
		for _, bad := range []string{"secret", "birdwatcher", "host", "rtsp://"} {
			if strings.Contains(text, bad) {
				t.Errorf("the %s holds %q:\n%s", name, bad, text)
			}
		}
	}
	if !strings.Contains(h.logs.String(), "the camera has no picture") {
		t.Errorf("the failure was not logged:\n%s", h.logs.String())
	}
	if got := h.health("feeder").Failure; got == "" {
		t.Error("the failure has no words")
	}
}

func TestACameraThatStopsSendingIsSaidToHaveNoPicture(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.StaleAfter = 30 * time.Millisecond })
	h.box.Apply([]config.Camera{feeder})
	src := h.next()
	h.send(src, 2, false)
	eventually(t, "the camera is watching", func() bool { return h.health("feeder").State == Watching })
	// The source stays open (capture reconnects by itself) but sends nothing.
	eventually(t, "it is said to have no picture", func() bool { return h.health("feeder").State == NoPicture })
	if line := h.box.Status()[0].Line; !strings.Contains(line, "no picture") {
		t.Errorf("the status line does not say so: %q", line)
	}
	h.send(src, 1, false)
	eventually(t, "it is watching again", func() bool { return h.health("feeder").State == Watching })
}

func TestClosingStopsEveryCameraAndSavesWhatItHolds(t *testing.T) {
	h := newHarness(t, nil)
	yard := config.Camera{Name: "yard", URL: "rtsp://10.0.0.6/s1"}
	h.box.Apply([]config.Camera{feeder, yard})
	a, b := h.next(), h.next()
	feederSrc := a
	h.send(feederSrc, 10, true) // a bird still in view when the program ends
	_ = b
	h.box.Close()
	for _, s := range []*fakeSource{a, b} {
		if !s.closed.Load() {
			t.Error("a source was left open")
		}
	}
	if h.sink.trackCount() != 1 || h.sink.visitsClosed() != 1 {
		t.Errorf("%d sightings and %d closed visits after close, want 1 and 1", h.sink.trackCount(), h.sink.visitsClosed())
	}
	for _, x := range h.box.Health() {
		if x.State != Stopped {
			t.Errorf("%s is %q after close", x.Name, x.State)
		}
	}
	// A late Apply is ignored.
	h.box.Apply([]config.Camera{feeder})
	h.box.Close()
}

// fakeLarge is a large stream.
type fakeLarge struct{ closed atomic.Bool }

func (*fakeLarge) Watch(*core.Frame)                        {}
func (*fakeLarge) Improve(context.Context, *core.Track) int { return 0 }
func (l *fakeLarge) Close()                                 { l.closed.Store(true) }

func TestTheLargeStreamIsOpenedOnceAndClosedWithTheCamera(t *testing.T) {
	var opened atomic.Int64
	large := &fakeLarge{}
	h := newHarness(t, func(d *Deps) {
		d.OpenLarge = func(context.Context, config.Camera) (Large, error) { opened.Add(1); return large, nil }
	})
	cam := feeder
	cam.LargeURL = "rtsp://u:p@host/big"
	h.box.Apply([]config.Camera{cam})
	a := h.next()
	a.end(errors.New("the stream stopped"))
	h.next()
	if n := opened.Load(); n != 1 {
		t.Errorf("the large stream was opened %d times across a reconnect, want 1", n)
	}
	h.box.Apply(nil)
	if !large.closed.Load() {
		t.Error("the large stream was left open")
	}
}

func TestALargeStreamThatCannotBeOpenedDoesNotStopTheCamera(t *testing.T) {
	h := newHarness(t, func(d *Deps) {
		d.OpenLarge = func(context.Context, config.Camera) (Large, error) {
			return nil, errors.New("the folder cannot be made for rtsp://birdwatcher:secret@host/big")
		}
	})
	cam := feeder
	cam.LargeURL = "rtsp://birdwatcher:secret@host/big"
	h.box.Apply([]config.Camera{cam})
	h.send(h.next(), 2, false)
	eventually(t, "the camera is watching", func() bool { return h.health("feeder").State == Watching })
	if strings.Contains(h.logs.String(), "secret") {
		t.Errorf("the log holds the password:\n%s", h.logs.String())
	}
}

func TestACameraWithNoNameOrANameUsedTwiceIsLeftOut(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{feeder, {Name: "", URL: "rtsp://x/y"}, feeder})
	h.next()
	if got := h.box.Health(); len(got) != 1 {
		t.Errorf("health: %+v", got)
	}
}

func TestTheHostAndAnEncodedPasswordAreHiddenOnTheirOwn(t *testing.T) {
	h := newHarness(t, nil)
	h.openErr = func(int, config.Camera) error {
		return errors.New("lookup porchcam.lan: no such host; tried pass@word and pass%40word as birdwatcher")
	}
	h.box.Apply([]config.Camera{{Name: "feeder", URL: "rtsp://birdwatcher:pass%40word@porchcam.lan:554/x"}})
	eventually(t, "a try has failed", func() bool { return h.health("feeder").Restarts >= 1 })
	for _, bad := range []string{"porchcam", "birdwatcher", "pass@word", "pass%40word"} {
		if strings.Contains(h.logs.String(), bad) {
			t.Errorf("the log holds %q:\n%s", bad, h.logs.String())
		}
	}
}

// failingFinder fails once, on the first frame it sees.
type failingFinder struct{ failed atomic.Bool }

func (f *failingFinder) Find(ctx context.Context, det []byte, scale float64) ([]core.Detection, error) {
	if f.failed.CompareAndSwap(false, true) {
		return nil, errors.New("the model broke")
	}
	return scriptFinder{}.Find(ctx, det, scale)
}

func TestAFailedBirdFinderRebuildsThePipeline(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.Finder = &failingFinder{} })
	h.box.Apply([]config.Camera{feeder})
	h.send(h.next(), 1, false)
	b := h.next()
	h.sighting(b)
	eventually(t, "a sighting is saved by the new pipeline", func() bool { return h.sink.trackCount() == 1 })
	if n := h.optCalls.Load(); n != 2 {
		t.Errorf("the pipeline was built %d times, want 2", n)
	}
	if got := h.health("feeder").Failure; got != "the bird finder failed" {
		t.Errorf("failure %q", got)
	}
}

func TestASilentSourceThatStaysOpenIsClosedAndItsVisitsWithIt(t *testing.T) {
	h := newHarness(t, func(d *Deps) { d.RebuildAfter = 60 * time.Millisecond })
	h.box.Apply([]config.Camera{feeder})
	a := h.next()
	h.send(a, 10, true) // a bird in view, then silence: the channel stays open
	eventually(t, "the sighting and its visit are closed", func() bool { return h.sink.visitsClosed() == 1 })
	if !a.closed.Load() {
		t.Error("the silent source was left open")
	}
	h.sighting(h.next())
	eventually(t, "the camera is watched again", func() bool { return h.sink.trackCount() == 2 })
	h.box.Close()
	h.ids(2)
}

// sizedSource is a source that knows its picture size.
type sizedSource struct{ *fakeSource }

func (sizedSource) Size() (int, int) { return fw, fh }

func TestRefreshStartsEveryCameraAgainWithNewOptions(t *testing.T) {
	var opens, options atomic.Int64
	b := New(Deps{
		Open: func(context.Context, config.Camera) (Frames, error) {
			opens.Add(1)
			return sizedSource{newSource()}, nil
		},
		Options: func(config.Camera) (pipeline.Options, error) {
			options.Add(1)
			return pipeline.Options{}, nil
		},
		Finder: scriptFinder{}, Namer: robinNamer{}, Sink: &memSink{},
		Log: slog.New(slog.NewTextHandler(&lockedBuffer{}, nil)),
	})
	defer b.Close()
	b.Apply([]config.Camera{{Name: "a", URL: "rtsp://h/a"}, {Name: "b", URL: "rtsp://h/b"}})
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("never: " + what)
			}
		}
	}
	until("both open", func() bool { return opens.Load() == 2 })
	until("the size is known", func() bool { h := b.Health(); return h[0].Width == fw && h[0].Height == fh })
	b.Refresh()
	until("both open again", func() bool { return opens.Load() == 4 && options.Load() == 4 })
	if h := b.Health(); len(h) != 2 || h[0].Name != "a" || h[1].Name != "b" {
		t.Errorf("after: %+v", h)
	}
	b.Close()
	b.Refresh()
	if opens.Load() != 4 {
		t.Error("a closed box started cameras")
	}
}
