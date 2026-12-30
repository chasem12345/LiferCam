package track

import (
	"testing"

	"lifercam/internal/core"
)

func TestATrackerStartedAfterANumberCarriesOnFromIt(t *testing.T) {
	var frames [][]core.Detection
	for i := 0; i < 10; i++ {
		frames = append(frames, []core.Detection{det(100+6*float64(i), 200, 40, 40, 0.8)})
	}
	tr := NewAfter("cam", DefaultOptions(), 41)
	r := run(tr, frames)
	if got := ids(r.updates[0]); len(got) != 1 || got[0] != 42 {
		t.Errorf("the first track is %v, want 42", got)
	}
	// A number below zero is no number: the first track is 1.
	if got := ids(run(NewAfter("cam", DefaultOptions(), -5), frames).updates[0]); len(got) != 1 || got[0] != 1 {
		t.Errorf("the first track is %v, want 1", got)
	}
}
