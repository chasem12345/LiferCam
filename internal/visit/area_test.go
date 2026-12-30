package visit

import (
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestAVisitIsWhereItsLongestSightingWas(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	a := New(DefaultOptions())
	add := func(id int64, from, length time.Duration, area string) core.Visit {
		ev := a.Add(core.Track{ID: id, Camera: "c", Start: t0.Add(from), End: t0.Add(from + length), Hits: 9, Species: "s", P: 0.9, Area: area})
		return ev[0].Visit
	}
	if v := add(1, 0, 2*time.Second, "Bath"); v.Area != "Bath" {
		t.Errorf("one sighting: %q", v.Area)
	}
	if v := add(2, 10*time.Second, 8*time.Second, "Feeder"); v.Area != "Feeder" {
		t.Errorf("a longer one: %q", v.Area)
	}
	if v := add(3, 30*time.Second, time.Second, "Ground"); v.Area != "Feeder" {
		t.Errorf("a shorter one: %q", v.Area)
	}
}
