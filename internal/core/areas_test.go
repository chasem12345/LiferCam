package core

import "testing"

var yard = []Area{
	{Name: "Ground", X0: 0, Y0: 0.5, X1: 1, Y1: 1},
	{Name: "Tray", X0: 0.4, Y0: 0.6, X1: 0.6, Y1: 0.8},
	{Name: "Feeder", X0: 0.1, Y0: 0.1, X1: 0.4, Y1: 0.4},
}

func TestAPointIsInTheSmallestAreaThatHoldsIt(t *testing.T) {
	for _, c := range []struct {
		what string
		x, y float64
		want string
	}{
		{"inside", 0.2, 0.2, "Feeder"},
		{"outside", 0.8, 0.2, ""},
		{"on an edge", 0.4, 0.25, "Feeder"},
		{"on a corner", 0.1, 0.1, "Feeder"},
		{"two overlapping", 0.5, 0.7, "Tray"},
		{"only the larger", 0.9, 0.9, "Ground"},
	} {
		if got := AreaAt(yard, c.x, c.y); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

func TestABirdIsWhereMostOfItsPicturesAre(t *testing.T) {
	at := func(x, y float64) Shot {
		return Shot{Box: Box{x*1000 - 10, y*500 - 10, x*1000 + 10, y*500 + 10}, FrameW: 1000, FrameH: 500}
	}
	for _, c := range []struct {
		what  string
		shots []Shot
		want  string
	}{
		{"two of three", []Shot{at(0.9, 0.9), at(0.2, 0.2), at(0.2, 0.3)}, "Feeder"},
		{"mostly in none", []Shot{at(0.2, 0.2), at(0.8, 0.2), at(0.8, 0.3)}, ""},
		{"split goes by the best picture", []Shot{at(0.9, 0.9), at(0.2, 0.2)}, "Ground"},
		{"no pictures", nil, ""},
		{"a picture with no size", []Shot{{Box: Box{1, 1, 2, 2}}}, ""},
	} {
		if got := AreaOf(yard, c.shots); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}
