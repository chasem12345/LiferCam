package visit

import (
	"reflect"
	"testing"
	"time"

	"lifercam/internal/core"
)

var t0 = time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

func sec(n float64) time.Time { return t0.Add(time.Duration(n * float64(time.Second))) }

const robin, jay = "avibase-ROBIN", "avibase-JAY"

// trk makes a finished track from start to end (seconds after t0).
func trk(id int64, species string, start, end, p float64) core.Track {
	return core.Track{ID: id, Camera: "cam1", Start: sec(start), End: sec(end), Hits: 10, Species: species, P: p}
}

func withShot(tr core.Track, quality float64) core.Track {
	tr.Shots = []core.Shot{{Quality: quality, Time: tr.Start}}
	return tr
}

func one(t *testing.T, ev []Event, kind Kind) Event {
	t.Helper()
	if len(ev) != 1 || ev[0].Kind != kind {
		t.Fatalf("events = %+v, want one %v", ev, kind)
	}
	return ev[0]
}

func TestOneTrackOneVisit(t *testing.T) {
	a := New(DefaultOptions())
	e := one(t, a.Add(trk(1, robin, 5, 20, 0.9)), Opened)
	v := e.Visit
	if v.ID != "cam1-20260501T080005.000-avibase-ROBIN" || v.Species != robin || v.P != 0.9 ||
		!v.Start.Equal(sec(5)) || !v.End.Equal(sec(20)) || v.Count != 1 || !reflect.DeepEqual(v.Tracks, []int64{1}) {
		t.Errorf("visit = %+v", v)
	}
	if ev := a.Tick(sec(40), time.Time{}); len(ev) != 0 {
		t.Errorf("closed too early: %+v", ev)
	}
	c := one(t, a.Tick(sec(50.1), time.Time{}), Closed)
	if c.Visit.ID != v.ID {
		t.Errorf("closed %v", c.Visit.ID)
	}
	if len(a.Flush()) != 0 {
		t.Error("flush after close gave events")
	}
}

func TestTimeZoneOfID(t *testing.T) {
	a := New(DefaultOptions())
	tr := trk(1, "", 0, 5, 0)
	tr.Start = tr.Start.In(time.FixedZone("x", 5*3600))
	if id := one(t, a.Add(tr), Opened).Visit.ID; id != "cam1-20260501T080000.000-unknown" {
		t.Errorf("id = %q", id)
	}
}

func TestMergeWithinGapButNotBeyond(t *testing.T) {
	a := New(DefaultOptions())
	first := one(t, a.Add(trk(1, robin, 0, 10, 0.9)), Opened).Visit
	e := one(t, a.Add(trk(2, robin, 20, 25, 0.8)), Updated) // 10 s gap
	if e.Visit.ID != first.ID || !reflect.DeepEqual(e.Visit.Tracks, []int64{1, 2}) || !e.Visit.End.Equal(sec(25)) {
		t.Errorf("visit = %+v", e.Visit)
	}
	// 30 s exactly still joins; 30.001 s does not.
	one(t, a.Add(trk(3, robin, 55, 56, 0.8)), Updated)
	e = one(t, a.Add(trk(4, robin, 86.001, 90, 0.8)), Opened)
	if e.Visit.ID == first.ID {
		t.Error("40 s apart joined")
	}
}

func TestTwoSpeciesInterleaved(t *testing.T) {
	a := New(DefaultOptions())
	a.Add(trk(1, robin, 0, 10, 0.9))
	a.Add(trk(2, jay, 5, 12, 0.9))
	a.Add(trk(3, robin, 15, 20, 0.9))
	a.Add(trk(4, jay, 18, 22, 0.9))
	ev := a.Flush()
	if len(ev) != 2 {
		t.Fatalf("%d visits", len(ev))
	}
	for _, e := range ev {
		if len(e.Visit.Tracks) != 2 || e.Visit.Count != 1 {
			t.Errorf("visit %+v", e.Visit)
		}
	}
	if ev[0].Visit.Species != robin || ev[1].Visit.Species != jay {
		t.Errorf("order: %v %v", ev[0].Visit.Species, ev[1].Visit.Species)
	}
}

func TestCount(t *testing.T) {
	cases := []struct {
		name string
		trs  []core.Track
		want int
	}{
		{"two overlapping", []core.Track{trk(1, robin, 0, 10, .9), trk(2, robin, 5, 15, .9)}, 2},
		{"three all overlapping", []core.Track{trk(1, robin, 0, 20, .9), trk(2, robin, 5, 15, .9), trk(3, robin, 8, 12, .9)}, 3},
		{"three, only pairs overlap", []core.Track{trk(1, robin, 0, 10, .9), trk(2, robin, 8, 18, .9), trk(3, robin, 16, 26, .9)}, 2},
		{"back to back is not overlap", []core.Track{trk(1, robin, 0, 10, .9), trk(2, robin, 10, 20, .9)}, 1},
		{"a point inside another", []core.Track{trk(1, robin, 0, 10, .9), trk(2, robin, 5, 5, .9)}, 2},
		{"sequential", []core.Track{trk(1, robin, 0, 5, .9), trk(2, robin, 10, 15, .9), trk(3, robin, 20, 25, .9)}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := New(DefaultOptions())
			for _, tr := range c.trs {
				a.Add(tr)
			}
			ev := a.Flush()
			if len(ev) != 1 || ev[0].Visit.Count != c.want {
				t.Errorf("count = %+v, want %d", ev, c.want)
			}
		})
	}
}

func TestOutOfOrderArrival(t *testing.T) {
	// A short track that started later ends first; the long one arrives after.
	a := New(DefaultOptions())
	first := one(t, a.Add(trk(2, robin, 10, 14, 0.8)), Opened).Visit
	e := one(t, a.Add(trk(1, robin, 0, 40, 0.9)), Updated)
	v := e.Visit
	if v.ID != first.ID {
		t.Errorf("id changed from %s to %s", first.ID, v.ID)
	}
	if !v.Start.Equal(sec(0)) || !v.End.Equal(sec(40)) || v.Count != 2 || !reflect.DeepEqual(v.Tracks, []int64{1, 2}) || v.P != 0.9 {
		t.Errorf("visit = %+v", v)
	}
}

func TestBridgeMergesOpenVisits(t *testing.T) {
	a := New(DefaultOptions())
	va := one(t, a.Add(trk(1, robin, 0, 10, 0.9)), Opened).Visit
	vb := one(t, a.Add(trk(3, robin, 50, 60, 0.8)), Opened).Visit // 40 s later: separate
	if va.ID == vb.ID {
		t.Fatal("not separate")
	}
	// A long track from 8 to 52 ends late and touches both.
	e := one(t, a.Add(trk(2, robin, 8, 52, 0.7)), Updated)
	if e.Visit.ID != va.ID || !reflect.DeepEqual(e.Merged, []string{vb.ID}) {
		t.Errorf("id %s merged %v", e.Visit.ID, e.Merged)
	}
	if !reflect.DeepEqual(e.Visit.Tracks, []int64{1, 2, 3}) || !e.Visit.Start.Equal(sec(0)) || !e.Visit.End.Equal(sec(60)) || e.Visit.Count != 2 {
		t.Errorf("visit = %+v", e.Visit)
	}
	if ev := a.Flush(); len(ev) != 1 {
		t.Errorf("%d visits left, want 1", len(ev))
	}
	if s := a.Stats(); s.Merged != 1 || s.Opened != 2 || s.Closed != 1 {
		t.Errorf("stats %+v", s)
	}
}

func TestClosedVisitIsNeverMergedOrChanged(t *testing.T) {
	a := New(DefaultOptions())
	one(t, a.Add(trk(1, robin, 0, 10, 0.9)), Opened)
	c := one(t, a.Tick(sec(100), time.Time{}), Closed).Visit
	e := one(t, a.Add(trk(2, robin, 12, 20, 0.9)), Opened) // within Gap of the closed one
	if e.Visit.ID == c.ID || len(e.Visit.Tracks) != 1 {
		t.Errorf("joined a closed visit: %+v", e.Visit)
	}
	if len(c.Tracks) != 1 || !c.End.Equal(sec(10)) {
		t.Errorf("closed snapshot changed: %+v", c)
	}
}

func TestTickWaitsForOlderLiveTrack(t *testing.T) {
	a := New(DefaultOptions())
	one(t, a.Add(trk(1, robin, 0, 10, 0.9)), Opened)
	// The visit ended at 10 s, so it is over by 70 s at 80 s; but a live track
	// that began at 20 s (before End+Gap = 40 s) may still join it.
	if ev := a.Tick(sec(80), sec(20)); len(ev) != 0 {
		t.Fatalf("closed with an older live track: %+v", ev)
	}
	// A live track that started at 40 s (not before End+Gap = 40) cannot join.
	one(t, a.Tick(sec(80), sec(40)), Closed)

	a = New(DefaultOptions())
	one(t, a.Add(trk(1, robin, 0, 10, 0.9)), Opened)
	if ev := a.Tick(sec(80), sec(39.9)); len(ev) != 0 {
		t.Fatalf("closed: %+v", ev)
	}
	// Once the live track ends and is added, the visit may close later.
	one(t, a.Add(trk(2, robin, 39.9, 70, 0.9)), Updated)
	if ev := a.Tick(sec(80), time.Time{}); len(ev) != 0 {
		t.Errorf("closed although the visit now ends at 70: %+v", ev)
	}
	one(t, a.Tick(sec(100.1), time.Time{}), Closed)
}

func TestUnknownAbsorption(t *testing.T) {
	t.Run("exactly one named visit", func(t *testing.T) {
		a := New(DefaultOptions())
		a.Add(withShot(trk(1, robin, 0, 10, 0.9), 0.5))
		u := withShot(trk(2, "", 5, 20, 0), 0.99)
		u.P = 0.99
		e := one(t, a.Add(u), Updated)
		v := e.Visit
		if v.Species != robin || !reflect.DeepEqual(v.Tracks, []int64{1, 2}) || !v.End.Equal(sec(20)) {
			t.Errorf("visit = %+v", v)
		}
		if v.Count != 1 || v.P != 0.9 || v.Best.Quality != 0.5 {
			t.Errorf("absorbed track changed count/P/best: %+v", v)
		}
		if a.Stats().Absorbed != 1 {
			t.Errorf("stats %+v", a.Stats())
		}
	})
	t.Run("within gap but not overlapping", func(t *testing.T) {
		a := New(DefaultOptions())
		a.Add(trk(1, robin, 0, 10, 0.9))
		one(t, a.Add(trk(2, "", 25, 26, 0)), Updated)
	})
	t.Run("two named visits", func(t *testing.T) {
		a := New(DefaultOptions())
		a.Add(trk(1, robin, 0, 10, 0.9))
		a.Add(trk(2, jay, 2, 12, 0.9))
		e := one(t, a.Add(trk(3, "", 5, 8, 0)), Opened)
		if e.Visit.Species != "" {
			t.Errorf("visit = %+v", e.Visit)
		}
	})
	t.Run("no named visit", func(t *testing.T) {
		a := New(DefaultOptions())
		one(t, a.Add(trk(1, "", 0, 10, 0)), Opened)
		e := one(t, a.Add(trk(2, "", 15, 20, 0)), Updated) // unknowns group among themselves
		if e.Visit.Species != "" || len(e.Visit.Tracks) != 2 || e.Visit.ID != "cam1-20260501T080000.000-unknown" {
			t.Errorf("visit = %+v", e.Visit)
		}
	})
	t.Run("far from the named visit", func(t *testing.T) {
		a := New(DefaultOptions())
		a.Add(trk(1, robin, 0, 10, 0.9))
		one(t, a.Add(trk(2, "", 100, 105, 0)), Opened)
	})
	t.Run("switched off", func(t *testing.T) {
		o := DefaultOptions()
		o.AbsorbUnknown = false
		a := New(o)
		a.Add(trk(1, robin, 0, 10, 0.9))
		one(t, a.Add(trk(2, "", 5, 8, 0)), Opened)
	})
}

func TestWeakTracksIgnored(t *testing.T) {
	a := New(DefaultOptions())
	weak := trk(1, robin, 0, 1, 0.5)
	weak.Hits = 1
	if ev := a.Add(weak); len(ev) != 0 {
		t.Errorf("weak track gave %+v", ev)
	}
	strong := trk(2, robin, 0, 1, 0.85) // one hit, but named with P >= 0.80
	strong.Hits = 1
	one(t, a.Add(strong), Opened)
	unnamed := trk(3, "", 0, 1, 0)
	unnamed.Hits = 1
	if ev := a.Add(unnamed); len(ev) != 0 {
		t.Errorf("one-hit unnamed track gave %+v", ev)
	}
	if s := a.Stats(); s.Added != 3 || s.Ignored != 2 {
		t.Errorf("stats %+v", s)
	}
	// MinDuration works the same way.
	o := DefaultOptions()
	o.MinDuration = 2 * time.Second
	a = New(o)
	if ev := a.Add(trk(1, robin, 0, 1, 0.5)); len(ev) != 0 {
		t.Errorf("short track gave %+v", ev)
	}
	one(t, a.Add(trk(2, robin, 0, 3, 0.5)), Opened)
}

func TestBestAndP(t *testing.T) {
	a := New(DefaultOptions())
	// Track 1: quality 0.9 at P 0.6 = 0.54. Track 2: quality 0.7 at P 0.9 = 0.63.
	a.Add(withShot(trk(1, robin, 0, 10, 0.6), 0.9))
	t2 := trk(2, robin, 12, 20, 0.9)
	t2.Shots = []core.Shot{{Quality: 0.7, Time: sec(12)}, {Quality: 0.2, Time: sec(15)}}
	e := one(t, a.Add(t2), Updated)
	if e.Visit.P != 0.9 || e.Visit.Best.Quality != 0.7 {
		t.Errorf("P %v best %v", e.Visit.P, e.Visit.Best.Quality)
	}
	// An unknown visit takes its best by quality alone.
	b := New(DefaultOptions())
	b.Add(withShot(trk(1, "", 0, 10, 0), 0.3))
	e = one(t, b.Add(withShot(trk(2, "", 12, 20, 0), 0.6)), Updated)
	if e.Visit.Best.Quality != 0.6 {
		t.Errorf("unknown best %v", e.Visit.Best.Quality)
	}
}

func TestTwoCamerasNeverMix(t *testing.T) {
	a := New(DefaultOptions())
	a.Add(trk(1, robin, 0, 10, 0.9))
	other := trk(2, robin, 5, 15, 0.9)
	other.Camera = "cam2"
	e := one(t, a.Add(other), Opened)
	if e.Visit.Camera != "cam2" || e.Visit.ID != "cam2-20260501T080005.000-avibase-ROBIN" {
		t.Errorf("visit = %+v", e.Visit)
	}
	u := trk(3, "", 6, 8, 0)
	u.Camera = "cam3"
	one(t, a.Add(u), Opened) // would be absorbed if cameras mixed
	if ev := a.Flush(); len(ev) != 3 {
		t.Errorf("%d visits, want 3", len(ev))
	}
}

func TestFlushClosesEverything(t *testing.T) {
	a := New(DefaultOptions())
	a.Add(trk(1, jay, 5, 10, 0.9))
	a.Add(trk(2, robin, 0, 10, 0.9))
	ev := a.Flush()
	if len(ev) != 2 || ev[0].Kind != Closed || ev[0].Visit.Species != robin {
		t.Errorf("flush = %+v", ev)
	}
	if s := a.Stats(); s.Opened != 2 || s.Closed != 2 {
		t.Errorf("stats %+v", s)
	}
}

func TestDeterministic(t *testing.T) {
	build := func() []Event {
		a := New(DefaultOptions())
		var all []Event
		for i, tr := range []core.Track{
			trk(3, robin, 50, 60, .8), trk(1, robin, 0, 10, .9), trk(2, jay, 5, 70, .9),
			trk(4, "", 8, 9, 0), trk(5, robin, 8, 52, .7),
		} {
			all = append(all, a.Add(tr)...)
			all = append(all, a.Tick(sec(float64(i)*3), time.Time{})...)
		}
		return append(all, a.Flush()...)
	}
	if !reflect.DeepEqual(build(), build()) {
		t.Error("two runs differ")
	}
}
