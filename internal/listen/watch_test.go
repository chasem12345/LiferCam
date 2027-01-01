package listen

import (
	"context"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/sound"
)

// lowTone is n hops of a loud 50 Hz tone.
func lowTone(n int) []byte {
	b := make([]byte, n*hopBytes)
	for i := 0; i < len(b)/2; i++ {
		v := int(20000 * math.Sin(2*math.Pi*50*float64(i)/sound.SampleRate))
		b[2*i], b[2*i+1] = byte(v), byte(v>>8)
	}
	return b
}

// peaks records the loudest sample of the newest hop of each window.
type peaks struct{ got chan float32 }

func (p peaks) Window(_ context.Context, s []float32) ([]sound.Score, error) {
	p.got <- sound.Peak(s[len(s)-sound.Hop/2:])
	return nil, nil
}
func (peaks) Close() {}

func TestTheModelHearsTheSoundThroughTheFilterAndAChangeCountsLive(t *testing.T) {
	m := peaks{make(chan float32, 64)}
	r := newRig(t, func(o *Options) { o.Load = func(string) (Model, error) { return m, nil } })
	r.h.SetFilters(map[string]config.SoundFilter{"feeder": {HighpassHz: 800}})
	e := r.open()
	defer e.Close()
	s := r.next()
	next := func() float32 {
		t.Helper()
		select {
		case p := <-m.got:
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("no window was scored")
			return 0
		}
	}
	send(s, lowTone(4))
	next()
	if p := next(); p > 0.01 {
		t.Fatalf("filtered, the tone still peaks at %v", p)
	}
	next()
	r.h.SetFilters(nil)
	send(s, lowTone(3))
	next()
	if p := next(); p < 0.5 {
		t.Fatalf("unfiltered, the tone peaks at only %v", p)
	}
	if r.opens.Load() != 1 {
		t.Fatal("the sound was opened again")
	}
}

func viewRig(t *testing.T, tune func(*Options)) *rig {
	return newRig(t, func(o *Options) {
		o.Linger, o.ViewGrace = 20*time.Millisecond, time.Hour
		if tune != nil {
			tune(o)
		}
	})
}

var viewed = Camera{Name: "feeder", URL: "rtsp://admin:s3cret@10.0.0.9/sub"}

// read takes n bytes from a viewer.
func read(t *testing.T, v io.Reader, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(v, b); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the viewer got nothing")
	}
	return b
}

func TestAViewerHearsWhatTheEarReadsOverNoSecondConnection(t *testing.T) {
	r := viewRig(t, nil)
	r.h.SetFilters(map[string]config.SoundFilter{"feeder": {HighpassHz: 800}})
	e := r.open()
	defer e.Close()
	s := r.next()
	v, err := r.h.Watch(context.Background(), viewed)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	// Cut in the middle of a sample; the viewer still gets whole ones, as they came.
	go func() { send(s, []byte{1, 2, 3}); send(s, []byte{4, 5, 6}) }()
	if got := string(read(t, v, 6)); got != "\x01\x02\x03\x04\x05\x06" {
		t.Fatalf("%q", got)
	}
	// A viewer that reads nothing never holds the ear up.
	for range 3 * viewerWaiting {
		send(s, []byte{0, 0})
	}
	if r.opens.Load() != 1 {
		t.Fatalf("%d openings", r.opens.Load())
	}
}

func TestASourceNobodyReadsIsOpenedForTheViewerAndLetGoAfter(t *testing.T) {
	r := viewRig(t, func(o *Options) { o.On = false })
	a, err := r.h.Watch(context.Background(), viewed)
	if err != nil {
		t.Fatal(err)
	}
	s := r.next()
	b, err := r.h.Watch(context.Background(), viewed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.h.Watch(context.Background(), viewed); err != ErrViewers {
		t.Fatalf("a third viewer: %v", err)
	}
	go send(s, []byte{7, 8})
	if string(read(t, a, 2)) != "\x07\x08" || string(read(t, b, 2)) != "\x07\x08" {
		t.Fatal("not both heard it")
	}
	a.Close()
	a.Close()
	if s.ctx.Err() != nil {
		t.Fatal("closed with a viewer left")
	}
	b.Close()
	eventually(t, "the stream opened for the viewers is closed", func() bool { return s.ctx.Err() != nil })
	if r.opens.Load() != 1 {
		t.Fatalf("%d openings", r.opens.Load())
	}
	if strings.Contains(r.logs.String(), "s3cret") {
		t.Fatal("the password was logged")
	}
}

func TestAViewersContextAndTheEndOfTheProgramEndIt(t *testing.T) {
	r := viewRig(t, func(o *Options) { o.On = false })
	ctx, cancel := context.WithCancel(context.Background())
	a, err := r.h.Watch(ctx, viewed)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.h.Watch(context.Background(), viewed)
	if err != nil {
		t.Fatal(err)
	}
	s := r.next()
	cancel()
	if _, err := a.Read(make([]byte, 2)); err != io.EOF {
		t.Fatal(err)
	}
	r.h.EndViewers()
	if _, err := b.Read(make([]byte, 2)); err != io.EOF || s.ctx.Err() == nil {
		t.Fatal("not ended", err)
	}
	if _, err := r.h.Watch(context.Background(), viewed); err == nil {
		t.Fatal("a viewer after the end")
	}
}

func TestWhatWasHeardLatelyIsKeptForThePage(t *testing.T) {
	r := viewRig(t, nil)
	e := r.open()
	s := r.next()
	send(s, hops(2, true))
	send(s, hops(1, false))
	eventually(t, "the run is remembered", func() bool { return len(r.h.Recent("feeder")) == 1 })
	e.Close()
	if got := r.h.Recent("feeder"); got[0].ID != "wren" || got[0].Start.IsZero() || len(r.h.Recent("other")) != 0 {
		t.Fatalf("%+v", got)
	}
}
