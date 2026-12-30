package birdid

import "testing"

// The expected numbers are copied by hand from LiferList's
// server tests for the finder boxes and the pipeline, which are the truth.

func TestContractConstants(t *testing.T) {
	if BoxMin != 0.10 || StoredMax != 50 {
		t.Error("a published threshold changed")
	}
}

func TestInsideShare(t *testing.T) {
	if got := InsideShare(Box{0, 0, 10, 10}, Box{20, 20, 30, 30}); got != 0 {
		t.Errorf("apart: %v", got)
	}
	if got := InsideShare(Box{2, 2, 4, 4}, Box{0, 0, 10, 10}); got != 1 {
		t.Errorf("contained: %v", got)
	}
	near(t, "asymmetric", InsideShare(Box{0, 0, 10, 10}, Box{2, 2, 4, 4}), 0.04, 1e-12)
	if got := InsideShare(Box{0, 0, 10, 10}, Box{5, 0, 15, 10}); got != 0.5 {
		t.Errorf("half: %v", got)
	}
	if got := InsideShare(Box{0, 0, 10, 10}, Box{10, 0, 20, 10}); got != 0 {
		t.Errorf("touching edges: %v", got)
	}
	if got := InsideShare(Box{5, 5, 5, 9}, Box{0, 0, 10, 10}); got != 0 {
		t.Errorf("no area: %v", got)
	}
}

func TestClipBox(t *testing.T) {
	if b, ok := ClipBox(Box{-50, -50, 150, 150}, 100, 100); !ok || b != (Box{0, 0, 100, 100}) {
		t.Errorf("%v %v", b, ok)
	}
	for _, b := range []Box{{200, 200, 300, 300}, {5, 5, 5, 9}, {10, 10, 10, 10}, {-20, 0, 0, 50}} {
		if _, ok := ClipBox(b, 100, 100); ok {
			t.Errorf("%v kept", b)
		}
	}
}
