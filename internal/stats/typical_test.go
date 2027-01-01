package stats

import "testing"

func TestTypicalHoursAreThePeakAndItsBusyNeighbours(t *testing.T) {
	var h [24]int
	h[6], h[7], h[8], h[9], h[10], h[15] = 1, 4, 6, 3, 2, 5
	if from, to, ok := Typical(h); !ok || from != 7 || to != 10 {
		t.Errorf("%d %d %v", from, to, ok)
	}
	if _, _, ok := Typical([24]int{8: TypicalMin - 1}); ok {
		t.Error("too few visits")
	}
	if from, to, ok := Typical([24]int{23: 20}); !ok || from != 23 || to != 24 {
		t.Errorf("at midnight: %d %d %v", from, to, ok)
	}
}
