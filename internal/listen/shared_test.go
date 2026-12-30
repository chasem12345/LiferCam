package listen

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func (r *rig) openShared() (*Ear, *Shared) {
	s := r.h.Shared("feeder")
	return r.h.Open(context.Background(), Camera{Name: "feeder", URL: "rtsp://10.0.0.9/sub", Shared: s},
		func(s string) string { return s }), s
}

// attached waits until the ear reads the run.
func attached(t *testing.T, s *Shared, w io.Writer) {
	t.Helper()
	eventually(t, "the ear listens to the watcher", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return w.(*sharedRun).reader != nil
	})
}

func TestTheEarHearsThroughTheWatchersConnection(t *testing.T) {
	r := newRig(t, nil)
	e, s := r.openShared()
	w := s.Run()
	attached(t, s, w)
	w.Write(hops(4, true))
	eventually(t, "three windows are scored", func() bool { return e.Health().Windows == 3 })
	if h := e.Health(); h.State != Listening {
		t.Errorf("health %+v", h)
	}
	w.Close() // the watcher's ffmpeg ends
	eventually(t, "the run is saved", func() bool { return len(r.runs()) == 1 })
	w = s.Run() // and is started again
	attached(t, s, w)
	w.Write(hops(2, true))
	w.Close()
	eventually(t, "the new sound has its own run", func() bool { return len(r.runs()) == 2 })
	if n := r.opens.Load(); n != 0 {
		t.Errorf("the ear opened %d connections of its own", n)
	}
}

func TestACameraWithoutSoundIsSaidSoThroughTheWatcherToo(t *testing.T) {
	r := newRig(t, nil)
	e, s := r.openShared()
	s.NoSound()
	eventually(t, "it is said to send no sound", func() bool { return e.Health().State == NoSound })
	if h := e.Health(); h.Why != WhyNoSound {
		t.Errorf("why %q", h.Why)
	}
	// The camera is started again, now with sound: no half hour's wait.
	w := s.Run()
	w.Write(hops(1, false))
	attached(t, s, w)
	w.Write(hops(1, false))
	eventually(t, "it listens", func() bool { return e.Health().State == Listening })
	if n := r.opens.Load(); n != 0 {
		t.Errorf("the ear opened %d connections of its own", n)
	}
}

func TestTheEarConnectsForItselfWhenThePicturesCannotCarryTheSound(t *testing.T) {
	r := newRig(t, nil)
	_, s := r.openShared()
	s.Alone()
	own := r.next()
	if n := r.opens.Load(); n != 1 {
		t.Errorf("%d openings", n)
	}
	send(own, hops(1, false))
	// The watcher has the sound again: the ear's own connection is let go.
	w := s.Run()
	w.Write(hops(1, false))
	select {
	case <-own.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the ear kept its own connection")
	}
	attached(t, s, w)
	if n := r.opens.Load(); n != 1 {
		t.Errorf("%d openings", n)
	}
	if strings.Contains(r.logs.String(), "level=WARN msg=\"the camera's sound stopped") {
		t.Errorf("moving back was warned of:\n%s", r.logs.String())
	}
}

func TestSoundNobodyReadsIsBoundedAndCountedAndKeptInWholeSamples(t *testing.T) {
	r := newRig(t, func(o *Options) { o.On = false })
	s := r.h.Shared("feeder")
	if s.Wanted() {
		t.Error("wanted with listening off")
	}
	w := s.Run().(*sharedRun)
	// With no reader nothing is kept, and nothing is counted as lost.
	w.Write(make([]byte, 3*sharedMost+1))
	if len(w.buf) != 0 || s.Dropped() != 0 {
		t.Fatalf("%d kept, %d dropped with no reader", len(w.buf), s.Dropped())
	}
	// A reader who joins in the middle of a sample starts at the next.
	st, err := s.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte{9, 1, 2, 3})
	p := make([]byte, 100)
	if n, err := st.Read(p); n != 2 || p[0] != 1 || p[1] != 2 || err != nil {
		t.Fatalf("read %d %v %v", n, p[:n], err)
	}
	// One that does not read: writing never waits, and memory stays bounded.
	started := time.Now()
	for range 1000 {
		w.Write(make([]byte, 6401))
	}
	if d := time.Since(started); d > 5*time.Second || len(w.buf) > sharedMost || s.Dropped() == 0 || s.Dropped()%2 != 0 {
		t.Errorf("%v, %d waiting, %d dropped", d, len(w.buf), s.Dropped())
	}
	passed := st.(interface{ passedOver() bool })
	if !passed.passedOver() || passed.passedOver() {
		t.Error("the loss is not said once")
	}
	w.Close()
	n, err := io.Copy(io.Discard, st)
	if err != nil || n%2 != 0 || n == 0 || st.Wait() != nil {
		t.Errorf("after the end %d bytes, %v", n, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.open(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("with no ffmpeg running, open gave %v", err)
	}
}
