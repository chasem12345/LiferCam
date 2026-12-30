package sound

import (
	"context"
	"testing"
	"time"
)

type shares map[string]float64

func (s shares) Recorded(string) (bool, bool)         { return true, true }
func (s shares) Listed(string) (bool, bool)           { return true, true }
func (s shares) MonthShare(id string) (float64, bool) { v, ok := s[id]; return v, ok }

func TestWhatIsUnlikely(t *testing.T) {
	p := shares{"longspur": 0.0008, "crane": 0.0016, "edge": UnlikelyShare, "jay": 0.03}
	for id, want := range map[string]bool{"longspur": true, "crane": true, "edge": false, "jay": false, "no table": false} {
		if got := Unlikely(p, id); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}

// at is a run of n windows of the second model's shape whose first starts
// from into the sound.
func at(id string, from time.Duration, n int) Run {
	last := from + time.Duration(n-1)*1500*time.Millisecond
	return Run{ID: id, From: from, To: last + 3*time.Second, Windows: n, Last: last}
}

func newOneOff() *OneOff { return &OneOff{Unlikely: func(id string) bool { return id == "crane" }} }

func judge(o *OneOff, runs ...Run) (judged, released []Run) {
	released = o.Judge(runs)
	return runs, released
}

func TestOneWindowOfAnUnlikelyBirdIsHeldAndASecondReleasesBoth(t *testing.T) {
	o := newOneOff()
	first, released := judge(o, at("crane", time.Minute, 1))
	if !first[0].Held || len(released) != 0 {
		t.Fatalf("first: %+v %+v", first, released)
	}
	// Exactly ten minutes after it still counts.
	second, released := judge(o, at("crane", time.Minute+ConfirmWithin, 1))
	if second[0].Held || len(released) != 1 || released[0].Held || released[0].From != time.Minute {
		t.Fatalf("second: %+v %+v", second, released)
	}
	// A third is near a confirmed one, and nothing is released twice.
	third, released := judge(o, at("crane", 2*time.Minute+ConfirmWithin, 1))
	if third[0].Held || len(released) != 0 {
		t.Fatalf("third: %+v %+v", third, released)
	}
}

func TestASecondWindowTooLateReleasesNothing(t *testing.T) {
	o := newOneOff()
	judge(o, at("crane", time.Minute, 1))
	late, released := judge(o, at("crane", time.Minute+ConfirmWithin+time.Second, 1))
	if !late[0].Held || len(released) != 0 {
		t.Fatalf("%+v %+v", late, released)
	}
	// The late one is the first of a new pair.
	next, released := judge(o, at("crane", 2*time.Minute+ConfirmWithin, 1))
	if next[0].Held || len(released) != 1 || released[0].From != time.Minute+ConfirmWithin+time.Second {
		t.Fatalf("%+v %+v", next, released)
	}
}

func TestTwoWindowsInOneRunAndLikelyBirdsPassAtOnce(t *testing.T) {
	got, released := judge(newOneOff(), at("crane", 0, 2), at("jay", 0, 1))
	if got[0].Held || got[1].Held || len(released) != 0 {
		t.Fatalf("%+v %+v", got, released)
	}
	got, _ = judge(&OneOff{}, at("crane", 0, 1))
	if got[0].Held {
		t.Error("held with no rule")
	}
}

func TestTwoRunsOfOneCallReleaseEachOther(t *testing.T) {
	got, released := judge(newOneOff(), at("crane", 0, 1), at("crane", time.Minute, 1))
	if got[0].Held || got[1].Held || len(released) != 0 {
		t.Fatalf("%+v %+v", got, released)
	}
}

func TestRunsWithClockTimesAreTimedByTheClock(t *testing.T) {
	o := newOneOff()
	t0 := time.Date(2026, 12, 26, 7, 0, 0, 0, time.UTC)
	run := func(start time.Time) Run {
		// A stream starts its sound anew after a gap, so From is no guide.
		r := at("crane", 0, 1)
		r.Start, r.End = start, start.Add(3*time.Second)
		return r
	}
	judge(o, run(t0))
	if late, _ := judge(o, run(t0.Add(time.Hour))); !late[0].Held {
		t.Error("an hour apart counted")
	}
	if soon, released := judge(o, run(t0.Add(time.Hour+time.Minute))); soon[0].Held || len(released) != 1 {
		t.Error("a minute apart did not count")
	}
}

type everyWindow struct{ shape Shape }

func (e everyWindow) Shape() Shape { return e.shape }
func (everyWindow) Window(context.Context, []float32) ([]Score, error) {
	return []Score{{ID: "jay", P: 0.9}}, nil
}

func TestARunCountsItsWindowsByTheModelsShape(t *testing.T) {
	for _, c := range []struct {
		shape     Shape
		windows   int
		last, end time.Duration
	}{
		{PerchShape, 3, 5 * time.Second, 10 * time.Second},
		{V3Shape, 5, 6 * time.Second, 9 * time.Second},
	} {
		length := int(c.end / time.Second * SampleRate)
		runs, windows := file(t, everyWindow{c.shape}, ListenOptions{}, length)
		if len(runs) != 1 || windows != c.windows || runs[0].Windows != c.windows || runs[0].Last != c.last || runs[0].To != c.end {
			t.Errorf("%+v: %d windows, %+v", c.shape, windows, runs)
		}
	}
}
