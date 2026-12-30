package listen

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"lifercam/internal/sound"
)

// threeSecond is a model of the second model's shape that hears a wren in
// every window whose newest sample is loud.
type threeSecond struct{ loudness }

func (threeSecond) Window(_ context.Context, s []float32) ([]sound.Score, error) {
	if len(s) != sound.V3Shape.Window {
		panic("a window of the wrong length")
	}
	return []sound.Score{{ID: "wren", P: float64(s[len(s)-1])}}, nil
}

// short is n hops of 1.5 s with every sample the same.
func short(n int, v int16) []byte {
	b := level(1, v)[:2*sound.V3Shape.Hop]
	var out []byte
	for range n {
		out = append(out, b...)
	}
	return out
}

func TestAThreeSecondModelShapesTheRunsAndTheirSound(t *testing.T) {
	var mu sync.Mutex
	var kept [][]int16
	r := newRig(t, func(o *Options) {
		o.Shape, o.GapAfter = sound.V3Shape, time.Minute
		o.Load = func(string) (Model, error) { return threeSecond{}, nil }
		o.Keep = func(_ context.Context, _ string, _ sound.Run, pcm []int16) error {
			mu.Lock()
			defer mu.Unlock()
			kept = append(kept, pcm)
			return nil
		}
	})
	e := r.open()
	s := r.next()
	sent := 0
	for _, v := range []int16{quiet, quiet, quiet, bird, bird, quiet, quiet, quiet} {
		send(s, short(1, v))
		sent++
		eventually(t, "it is scored", func() bool { return e.Health().Windows == int64(max(sent-1, 0)) })
	}
	eventually(t, "the sound is kept", func() bool { mu.Lock(); defer mu.Unlock(); return len(kept) == 1 })
	run := r.runs()[0]
	// Hops 3 and 4 are loud, so the windows that end with them: 3 to 6 s and
	// 4.5 to 7.5 s.
	if run.From != 3*time.Second || run.To != 7500*time.Millisecond || run.Windows != 2 || run.Last != 4500*time.Millisecond {
		t.Fatalf("run %+v", run)
	}
	mu.Lock()
	defer mu.Unlock()
	// The run and a second on each side.
	if got := len(kept[0]); got != int(6.5*sound.SampleRate) {
		t.Errorf("%d samples kept, want 6.5 s", got)
	}
}

func TestAnUnlikelyBirdIsSavedHeldAndSavedAgainWhenHeardTwice(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Unlikely = func(string) bool { return true }
		o.GapAfter = time.Minute
	})
	e := r.open()
	s := r.next()
	send(s, hops(2, true)) // one window
	send(s, hops(1, false))
	eventually(t, "the run is saved", func() bool { return len(r.runs()) == 1 })
	if !r.runs()[0].Held {
		t.Fatalf("not held: %+v", r.runs()[0])
	}
	send(s, hops(1, true))
	send(s, hops(1, false))
	eventually(t, "both are saved", func() bool { return len(r.runs()) == 3 })
	runs := r.runs()
	if runs[1].Held || runs[2].Held || !runs[1].Start.Equal(runs[0].Start) {
		t.Errorf("released %+v", runs)
	}
	_ = e
}

func TestChangingTheModelEndsTheRunsAndLoadsTheOther(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Name, o.GapAfter = "perch", time.Minute })
	e := r.open()
	s := r.next()
	send(s, hops(3, true))
	eventually(t, "two windows are scored", func() bool { return e.Health().Windows == 2 })

	dir := t.TempDir()
	other := Spec{Name: "birdnet3", Dir: dir, Files: []string{"m"}, Shape: sound.V3Shape,
		Load: func(string) (Model, error) { return threeSecond{}, nil }}
	if err := os.WriteFile(filepath.Join(dir, "m"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.h.SetModel(other)
	if st := r.h.Status(); st.Model != "birdnet3" || st.Window != 3*time.Second || st.Missing {
		t.Fatalf("status %+v", st)
	}
	eventually(t, "the old model is unloaded", func() bool { return r.closed.Load() == 1 })
	send(s, short(3, bird))
	eventually(t, "the old run is saved", func() bool { return len(r.runs()) == 1 })
	if run := r.runs()[0]; run.Windows != 2 || run.To != 7500*time.Millisecond {
		t.Errorf("the old model's run %+v", run)
	}
	eventually(t, "the new model scores", func() bool { return e.Health().Windows == 2 })
	close(s.ch)
	eventually(t, "the new run is saved", func() bool { return len(r.runs()) == 2 })
	if run := r.runs()[1]; run.Windows != 2 || run.To != 4500*time.Millisecond {
		t.Errorf("the new model's run %+v", run)
	}
}
