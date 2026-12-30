package pipeline

import (
	"testing"

	"lifercam/internal/core"
)

func TestASightingSaysWhichAreaItWasIn(t *testing.T) {
	areas := []core.Area{{Name: "Feeder", X0: 0, Y0: 0, X1: 0.5, Y1: 1}, {Name: "Bath", X0: 0.6, Y0: 0, X1: 1, Y1: 1}}
	sink, _, _ := play(t, 200, []bird{
		{from: 0, to: 30, x: 40, y: 100, size: 60, rgb: red},
		{from: 0, to: 30, x: 450, y: 100, size: 50, rgb: blue},
	}, Options{Areas: func() []core.Area { return areas }})
	got := map[string]string{}
	for _, v := range sink.visits {
		got[v.Species] = v.Area
	}
	if got["red"] != "Feeder" || got["blue"] != "Bath" {
		t.Errorf("visits in %v", got)
	}
}
