package sound

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestARareBirdNeedsAHigherFloorAndACommonOneTheUsual(t *testing.T) {
	for _, c := range []struct{ share, want float64 }{
		{0.03, 0.5},      // a common bird
		{0.001, 0.5},     // just common enough
		{0.0005, 2. / 3}, // half as common as that
		{0.0001, 1 / 1.1},
		{0.00001, 1 / 1.01},
	} {
		if got := RareFloor(c.share); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("share %v: floor %v, want %v", c.share, got, c.want)
		}
	}
	// No share at all, or a share that is not a number: never heard.
	for _, share := range []float64{0, -1, math.NaN()} {
		if RareFloor(share) <= 1 {
			t.Errorf("share %v: floor %v can be reached", share, RareFloor(share))
		}
	}
	// The floor only ever goes down as a bird gets more common.
	last := 2.0
	for share := 1e-7; share < 0.1; share *= 1.5 {
		f := RareFloor(share)
		if f > last || f < DefaultFloor {
			t.Fatalf("share %v: floor %v after %v", share, f, last)
		}
		last = f
	}
}

func TestASpeciesBelowItsOwnFloorIsNotHeardButStillScored(t *testing.T) {
	// sp-a at 0.8 is rare here and needs 0.9; sp-b at 0.6 is common.
	f := &fake{labels: five(t), script: func(n int) map[int]float32 {
		if n == 1 {
			return map[int]float32{0: logitFor(0.95), 1: logitFor(0.6)}
		}
		return map[int]float32{0: logitFor(0.8), 1: logitFor(0.6)}
	}}
	var scores []Score
	l := NewListener(f, ListenOptions{
		FloorFor: func(id string) float64 {
			if id == "sp-a" {
				return 0.9
			}
			return 0.1 // under the usual floor: the usual floor holds
		},
		OnWindow: func(w WindowResult) { scores = w.Scores },
	})
	runs, err := l.Feed(context.Background(), tone(10*s), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	last, err := l.Finish(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	runs = append(runs, last...)
	SortRuns(runs)
	// Windows start at 0, 2.5 and 5 s. sp-a is heard in the second alone.
	check(t, runs, want{"sp-b", 0, 10000, 0.6}, want{"sp-a", 2500, 7500, 0.95})
	// The last window: sp-a at 0.8 is not heard, and is still among the scores.
	if best := Top(scores, 1); len(best) != 1 || best[0].ID != "sp-a" {
		t.Fatalf("the scores of a window lost a species: %v", scores)
	}
}
