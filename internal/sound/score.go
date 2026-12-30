package sound

import (
	"cmp"
	"math"
	"slices"
)

// The calibration LiferList measured for this model: p = sigmoid(Slope*logit
// + Intercept). The head's logits are not probabilities on their own.
const (
	Slope     = 0.97
	Intercept = -10
	// DefaultFloor is the p from which a species counts as heard in a window.
	DefaultFloor = 0.5
)

// Calibrate turns one of the head's logits into a probability.
func Calibrate(logit float32) float64 {
	return 1 / (1 + math.Exp(-(Slope*float64(logit) + Intercept)))
}

// Score is one species' probability in one window.
type Score struct {
	ID string
	P  float64
}

// byBest orders scores by p, best first, ties by id.
func byBest(a, b Score) int {
	return cmp.Or(cmp.Compare(b.P, a.P), cmp.Compare(a.ID, b.ID))
}

// Top returns the n best scores, best first. It does not change scores.
func Top(scores []Score, n int) []Score {
	if n <= 0 {
		return nil
	}
	out := slices.Clone(scores)
	slices.SortFunc(out, byBest)
	return out[:min(n, len(out))]
}

// Filter keeps the scores whose species allow accepts: a hard keep or drop,
// applied before the floor. A nil allow keeps everything. It reuses scores'
// storage.
func Filter(scores []Score, allow func(id string) bool) []Score {
	if allow == nil {
		return scores
	}
	out := scores[:0]
	for _, s := range scores {
		if allow(s.ID) {
			out = append(out, s)
		}
	}
	return out
}
