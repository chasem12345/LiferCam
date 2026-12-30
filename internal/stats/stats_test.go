package stats

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func chicago(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestAVisitAroundMidnightFallsOnItsOwnDayInThePagesZone(t *testing.T) {
	loc := chicago(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, loc)
	tl := NewTally(now, loc)
	for _, at := range []time.Time{
		time.Date(2026, 12, 22, 23, 59, 0, 0, loc),
		time.Date(2026, 12, 23, 0, 1, 0, 0, loc),
	} {
		tl.Watched(at.UTC())
		tl.Count(at.UTC(), at.UTC().Add(time.Minute))
	}
	f := tl.Figures()
	if f.Days != 2 || f.Last7[5].Visits != 1 || f.Last7[6].Visits != 1 {
		t.Errorf("days %d, last week %+v", f.Days, f.Last7)
	}
	if f.HoursDay[0] != 1 || f.HoursDay[23] != 0 || f.Hours30[23] != 1 || f.Hours30[0] != 1 {
		t.Errorf("today %v, 30 days %v", f.HoursDay, f.Hours30)
	}
}

func TestDaysAndHoursStayRightWhenClocksChange(t *testing.T) {
	loc := chicago(t)
	// Clocks went forward on 8 March 2026 and back on 1 November 2026.
	for _, c := range []struct {
		name string
		day  time.Time
	}{
		{"forward", time.Date(2026, 3, 8, 0, 0, 0, 0, loc)},
		{"back", time.Date(2026, 11, 1, 0, 0, 0, 0, loc)},
	} {
		y, m, d := c.day.Date()
		late := time.Date(y, m, d, 23, 30, 0, 0, loc)
		early := time.Date(y, m, d, 0, 30, 0, 0, loc)
		before := time.Date(y, m, d-8, 23, 30, 0, 0, loc)
		tl := NewTally(time.Date(y, m, d+1, 0, 10, 0, 0, loc), loc)
		for _, at := range []time.Time{early, late, before} {
			tl.Count(at, at)
		}
		f := tl.Figures()
		if f.Days != 2 || f.Last7[5].Visits != 2 || f.Last7[5].Start.Day() != d || f.Hours30[0] != 1 || f.Hours30[23] != 2 {
			t.Errorf("%s: days %d, last week %+v, hours %v", c.name, f.Days, f.Last7, f.Hours30)
		}
		if got := BackAfter(before, early, loc); got != 8 {
			t.Errorf("%s: back after %d, want 8", c.name, got)
		}
	}
	// The hour that happens twice counts both.
	tl := NewTally(time.Date(2026, 11, 1, 12, 0, 0, 0, loc), loc)
	first := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC) // 1:30 before the change
	for _, at := range []time.Time{first, first.Add(time.Hour)} {
		tl.Count(at, at)
	}
	if f := tl.Figures(); f.HoursDay[1] != 2 {
		t.Errorf("the repeated hour: %v", f.HoursDay)
	}
}

func TestHowRegularASpeciesIs(t *testing.T) {
	for _, c := range []struct {
		seen, watched int
		want          Regularity
	}{
		{6, 6, NoLabel}, {7, 7, Daily}, {8, 10, Daily}, {7, 10, Regular}, {4, 10, Regular},
		{3, 10, Occasional}, {1, 10, Occasional}, {2, 30, Rare}, {0, 7, Rare},
	} {
		if got := Label(c.seen, c.watched); got != c.want {
			t.Errorf("seen %d of %d: %q, want %q", c.seen, c.watched, got, c.want)
		}
	}
}

func TestOnlyTheLastThirtyDaysDecideTheLabel(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	r := NewRecent(now, time.UTC)
	for age := range 40 {
		r.Watched(now.AddDate(0, 0, -age))
		if age >= 30 {
			r.Seen("old", now.AddDate(0, 0, -age))
		}
	}
	r.Seen("edge", now.AddDate(0, 0, -29))
	if r.Label("old") != Rare || len(r.seen["edge"]) != 1 || len(r.watched) != 30 {
		t.Errorf("old %q, edge %d, watched %d", r.Label("old"), len(r.seen["edge"]), len(r.watched))
	}
}

func TestBackAfterNeedsAWeekAndAnEarlierVisit(t *testing.T) {
	day := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	if got := BackAfter(time.Time{}, day, time.UTC); got != 0 {
		t.Errorf("seen for the first time: %d", got)
	}
	for gap, want := range map[int]int{1: 0, 6: 0, 7: 7, 40: 40} {
		if got := BackAfter(day.AddDate(0, 0, -gap), day, time.UTC); got != want {
			t.Errorf("gap %d: %d", gap, got)
		}
		tl := NewTally(day, time.UTC)
		tl.Count(day, day)
		tl.Count(day.AddDate(0, 0, -gap), day.AddDate(0, 0, -gap))
		if got := tl.Figures().BackAfter; got != want {
			t.Errorf("gap %d in the figures: %d", gap, got)
		}
	}
}

func TestMonthsRunBackTwelveWithEmptyOnes(t *testing.T) {
	now := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	tl := NewTally(now, time.UTC)
	for _, at := range []time.Time{
		now, time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 3, 31, 23, 0, 0, 0, time.UTC),
	} {
		tl.Count(at, at)
	}
	f := tl.Figures()
	if len(f.Months) != 12 || f.Months[0].Visits != 1 || f.Months[11].Visits != 1 || f.Months[10].Visits != 0 ||
		f.Months[0].Start.Month() != time.April || f.Months[10].Start.Month() != time.February || f.Visits != 3 {
		t.Errorf("%+v", f.Months)
	}
}
