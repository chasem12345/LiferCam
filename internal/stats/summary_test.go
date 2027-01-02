package stats

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/store"
	"lifercam/internal/sun"
)

type made struct {
	t  *testing.T
	st *store.Store
	n  int
}

func newMade(t *testing.T) *made {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, r := range []store.Run{{ID: "live1", Mode: "live"}, {ID: "live2", Mode: "live"}, {ID: "replay", Mode: "replay"}} {
		if err := st.BeginRun(r); err != nil {
			t.Fatal(err)
		}
	}
	return &made{t: t, st: st}
}

func (m *made) visit(run, species string, at time.Time) string {
	m.t.Helper()
	m.n++
	id := fmt.Sprintf("v%d", m.n)
	if err := m.st.SaveVisit(run, core.Visit{ID: id, Camera: "feeder", Species: species, P: 0.9, Start: at, End: at.Add(20 * time.Second), Count: 1}, true); err != nil {
		m.t.Fatal(err)
	}
	return id
}

func (m *made) yes(species ...string) {
	m.t.Helper()
	for _, s := range species {
		if err := m.st.SetFeeder(s, store.AnswerYes); err != nil {
			m.t.Fatal(err)
		}
	}
}

func (m *made) hear(species string, at time.Time) {
	m.t.Helper()
	if err := m.st.SaveHeard("live1", []store.Heard{{Camera: "feeder", Species: species, Start: at, End: at.Add(10 * time.Second), P: 0.8, Windows: 2}}); err != nil {
		m.t.Fatal(err)
	}
}

func (m *made) summary(from, to, now time.Time, where *Where) Summary {
	m.t.Helper()
	s, err := LoadSummary(m.st, from, to, now, from.Location(), where)
	if err != nil {
		m.t.Fatal(err)
	}
	return s
}

// The day page counts the effective visits of a day and the species page those
// of a species; a summary of the same days must give the same numbers.
func TestASummaryAgreesWithTheDayAndSpeciesPages(t *testing.T) {
	loc := chicago(t)
	m := newMade(t)
	m.yes("card", "wren", "jay")
	if err := m.st.SetFeeder("rare", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	species := []string{"card", "wren", "jay", "rare", "new", ""}
	rnd := rand.New(rand.NewPCG(3, 4))
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, loc) // the clocks go back on 1 November
	for range 1500 {
		run := []string{"live1", "live2", "replay"}[rnd.IntN(3)]
		at := start.Add(time.Duration(rnd.Int64N(int64(75 * 24 * time.Hour))))
		id := m.visit(run, species[rnd.IntN(len(species))], at)
		var verdict, as string
		switch rnd.IntN(12) {
		case 0:
			verdict = store.VerdictRight
		case 1:
			verdict, as = store.VerdictRenamed, species[rnd.IntN(3)]
		case 2:
			verdict = store.VerdictRenamed // does not know
		case 3:
			verdict = store.VerdictNotBird
		default:
			continue
		}
		if err := m.st.SetMark(run, id, verdict, as); err != nil {
			t.Fatal(err)
		}
	}
	m.yes("card", "wren", "jay") // marking may have answered more
	now := start.AddDate(0, 0, 80)

	// As the day page works it out.
	dayOf := func(day time.Time) (visits, waiting int, by map[string]int) {
		eff, err := m.st.EffVisits("", day, day.AddDate(0, 0, 1))
		if err != nil {
			t.Fatal(err)
		}
		by = map[string]int{}
		for _, e := range eff {
			switch {
			case e.NotBird || e.Species == "":
			case e.Counted:
				visits++
				by[e.Species]++
			default:
				waiting++
			}
		}
		return visits, waiting, by
	}
	var total int
	for i := range 76 {
		day := start.AddDate(0, 0, i)
		visits, waiting, by := dayOf(day)
		s := m.summary(day, day, now, nil)
		if s.Visits != visits || s.Species != len(by) || s.Waiting != waiting || s.Daily[0].Visits != visits {
			t.Fatalf("%s: summary %d visits %d species %d waiting, day page %d %d %d",
				day.Format("2 Jan"), s.Visits, s.Species, s.Waiting, visits, len(by), waiting)
		}
		for _, r := range s.Table {
			if r.Visits != by[r.Species] {
				t.Fatalf("%s %s: %d, %d", day.Format("2 Jan"), r.Species, r.Visits, by[r.Species])
			}
		}
		total += visits
	}
	if total == 0 {
		t.Fatal("nothing counted: the test says nothing")
	}

	// All the days at once, against the species pages.
	all := m.summary(start, start.AddDate(0, 0, 79), now, nil)
	if all.Visits != total || len(all.New) != all.Species || all.Before != nil {
		t.Fatalf("all: %d visits (days add up to %d), %d new of %d, before %v", all.Visits, total, len(all.New), all.Species, all.Before)
	}
	for _, r := range all.Table {
		f, err := Load(m.st, r.Species, now, loc)
		if err != nil {
			t.Fatal(err)
		}
		if f.Visits != r.Visits || f.Days != r.Days || !f.First.Equal(r.First) || !f.Last.Equal(r.Last) {
			t.Errorf("%s: summary %d visits %d days %v %v, species page %d %d %v %v", r.Species, r.Visits, r.Days, r.First, r.Last, f.Visits, f.Days, f.First, f.Last)
		}
	}
	hours := 0
	for _, n := range all.Hours {
		hours += n
	}
	if hours != total {
		t.Errorf("the hours add up to %d, not %d", hours, total)
	}

	// The days before, and what is new, against the same rule row by row.
	from, to := start.AddDate(0, 0, 40), start.AddDate(0, 0, 46)
	s := m.summary(from, to, now, nil)
	var before Totals
	sp, watched := map[string]bool{}, 0
	for i := 33; i < 40; i++ {
		v, _, by := dayOf(start.AddDate(0, 0, i))
		before.Visits += v
		for id := range by {
			sp[id] = true
		}
		eff, err := m.st.EffVisits("", start.AddDate(0, 0, i), start.AddDate(0, 0, i+1))
		if err != nil {
			t.Fatal(err)
		}
		if len(eff) > 0 {
			watched++
		}
	}
	before.Species, before.Watched = len(sp), watched
	if s.Before == nil || *s.Before != before {
		t.Errorf("the week before: %+v, want %+v", s.Before, before)
	}
}

func TestNewSpeciesReturnsAndSingleDaysAreFound(t *testing.T) {
	loc := chicago(t)
	m := newMade(t)
	m.yes("card", "wren", "jay")
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, loc) }
	m.visit("live1", "card", at(1, 9))
	m.visit("live1", "wren", at(2, 9))
	for d := 10; d <= 13; d++ {
		m.visit("live1", "card", at(d, 9))
		m.visit("live1", "card", at(d, 10))
	}
	m.visit("live1", "wren", at(12, 9)) // 10 days after 2 December
	m.visit("live1", "jay", at(11, 15)) // never before
	m.visit("replay", "jay", at(3, 15)) // a replay is nobody's first
	s := m.summary(at(10, 0), at(14, 0), at(14, 12), nil)
	if len(s.New) != 1 || s.New[0].Species != "jay" || s.New[0].Day.Day() != 11 {
		t.Errorf("new: %+v", s.New)
	}
	// card was last seen on 1 December, 9 days before the 10th.
	if len(s.Back) != 2 || s.Back[0].Species != "wren" || s.Back[0].Away != 10 || s.Back[1].Species != "card" || s.Back[1].Away != 9 {
		t.Errorf("back: %+v", s.Back)
	}
	if !slices.Equal(s.Once, []string{"jay", "wren"}) || !slices.Equal(s.Most, []string{"card"}) || s.MostN != 8 {
		t.Errorf("once %v, most %v %d", s.Once, s.Most, s.MostN)
	}
	if s.Busiest.Start.Day() != 11 || s.Busiest.Visits != 3 {
		t.Errorf("busiest: %+v", s.Busiest)
	}
	if s.Days != 5 || s.Watched != 4 || s.Before != nil {
		t.Errorf("days %d watched %d before %+v", s.Days, s.Watched, s.Before)
	}
}

func TestTheDawnChorusAndTheVisitsAreSetAgainstSunrise(t *testing.T) {
	loc := chicago(t)
	m := newMade(t)
	m.yes("card", "robin", "wren", "owl", "crow")
	where := &Where{36.154, -95.99}
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, loc) }
	now := day(24).Add(20 * time.Hour)
	if s := m.summary(day(21), day(23), now, where); s.Listened || len(s.Dawn) != 0 {
		t.Error("it listened with nothing heard")
	}
	if err := m.st.SetFeeder("rare", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	rise := func(d int) time.Time { return where.SunOn(day(d), loc).Rise }
	for d, off := range map[int]int{21: -20, 22: -10, 23: 0} {
		m.hear("robin", rise(d).Add(time.Duration(off)*time.Minute))
		m.hear("robin", rise(d).Add(30*time.Minute))
		m.hear("rare", rise(d))
	}
	m.hear("wren", rise(22).Add(89*time.Minute))
	m.hear("owl", rise(22).Add(-2*time.Hour)) // too early
	m.hear("crow", rise(22).Add(3*time.Hour)) // too late
	m.visit("live1", "card", rise(21).Add(-5*time.Minute))
	m.visit("live1", "card", where.SunOn(day(22), loc).Set.Add(3*time.Minute+30*time.Second))

	s := m.summary(day(21), day(23), now, where)
	want := []Dawn{{Species: "robin", Mornings: 3, Offset: -10 * time.Minute}, {Species: "wren", Mornings: 1, Offset: 89 * time.Minute}}
	if !s.Listened || s.Mornings != 3 || !slices.Equal(s.Dawn, want) {
		t.Errorf("dawn %v %d %+v", s.Listened, s.Mornings, s.Dawn)
	}
	// What was heard counts beside the visits, not as visits; the bird ruled
	// out counts nowhere.
	if s.Visits != 2 || s.Heard != 9 || s.Species != 5 || s.Detections() != 11 {
		t.Errorf("visits %d, heard %d, species %d", s.Visits, s.Heard, s.Species)
	}
	if s.Earliest == nil || s.Earliest.Offset != -5*time.Minute || s.Latest == nil || s.Latest.Offset != 3*time.Minute {
		t.Errorf("against the sun: %+v %+v", s.Earliest, s.Latest)
	}
	one := m.summary(day(22), day(22), now, where)
	if len(one.Dawn) != 2 || !one.Dawn[0].First.Equal(rise(22).Add(-10*time.Minute)) {
		t.Errorf("one morning: %+v", one.Dawn)
	}
	m.hear("robin", day(24).Add(time.Hour))
	if s := m.summary(day(24), day(24), day(24).Add(4*time.Hour), where); !s.NotYet || len(s.Dawn) != 0 {
		t.Errorf("before sunrise: %+v", s)
	}
	if s := m.summary(day(21), day(23), now, nil); !s.Listened || s.SunFirst != nil || s.Earliest != nil || len(s.Dawn) != 0 {
		t.Errorf("with no place: %+v", s)
	}
}

func TestAPolarNightSummaryHasNoDawn(t *testing.T) {
	m := newMade(t)
	m.yes("card")
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	m.visit("live1", "card", at)
	m.hear("robin", at)
	s := m.summary(at, at, at.Add(time.Hour), &Where{78.22, 15.63})
	if s.SunFirst == nil || s.SunFirst.Kind != sun.AlwaysDown || s.Earliest != nil || len(s.Dawn) != 0 || s.Visits != 1 {
		t.Errorf("%+v", s)
	}
}

func TestDailyCountsAddUpToWeeksAndMonths(t *testing.T) {
	var daily []Count
	for i := range 40 {
		daily = append(daily, Count{time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC), 1})
	}
	w, mo := ByWeek(daily), ByMonth(daily)
	// 1 January 2026 is a Thursday.
	if len(w) != 7 || w[0].Visits != 4 || w[1].Visits != 7 || w[1].Start.Day() != 5 || len(mo) != 2 || mo[0].Visits != 31 || mo[1].Visits != 9 {
		t.Errorf("%v\n%v", w, mo)
	}
}

func TestWhatWasHeardCountsInASummaryOnceItsSpeciesIsAnsweredYes(t *testing.T) {
	m := newMade(t)
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	m.yes("jay", "wren", "card", "tit")
	if err := m.st.SetFeeder("crow", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	m.hear("jay", at(1, 9)) // heard long before: not new
	m.hear("jay", at(6, 9)) // in the days just before
	m.visit("live1", "card", at(1, 9))
	m.hear("card", at(12, 9)) // back after 11 days, heard
	m.hear("wren", at(11, 8)) // new, first heard
	m.visit("live1", "tit", at(11, 10))
	m.hear("tit", at(11, 9))  // new: heard an hour before it was seen
	m.hear("owl", at(12, 7))  // no answer: waits, counts nowhere
	m.hear("crow", at(12, 7)) // ruled out
	s := m.summary(at(10, 0), at(14, 0), at(14, 20), nil)
	if s.Visits != 1 || s.Heard != 3 || s.Species != 3 || s.HeardWaiting != 1 || s.Waiting != 0 || s.Watched != 2 {
		t.Errorf("visits %d heard %d species %d heard waiting %d watched %d", s.Visits, s.Heard, s.Species, s.HeardWaiting, s.Watched)
	}
	if len(s.New) != 2 || s.New[0] != (Arrival{"tit", at(11, 0), false}) || s.New[1] != (Arrival{"wren", at(11, 0), true}) {
		t.Errorf("new: %+v", s.New)
	}
	if len(s.Back) != 1 || s.Back[0].Species != "card" || s.Back[0].Away != 11 || !s.Back[0].Heard {
		t.Errorf("back: %+v", s.Back)
	}
	var tit, owl SpeciesDays
	for _, r := range s.Table {
		switch r.Species {
		case "tit":
			tit = r
		case "owl":
			owl = r
		}
	}
	if tit.Visits != 1 || tit.Heard != 1 || tit.Days != 1 || !tit.First.Equal(at(11, 9)) || owl.Species != "" {
		t.Errorf("rows: %+v", s.Table)
	}
	if s.HeardHours[9] != 2 || s.HeardDaily[1].Visits != 2 || s.HeardDaily[2].Visits != 1 || !slices.Equal(s.Most, []string{"tit"}) {
		t.Errorf("hours %v daily %v most %v", s.HeardHours, s.HeardDaily, s.Most)
	}
	if s.Before == nil || *s.Before != (Totals{Heard: 1, Species: 1, Watched: 1}) {
		t.Errorf("before: %+v", s.Before)
	}
	// Once it is answered yes, the owl counts as any other: first heard.
	m.yes("owl")
	if s := m.summary(at(10, 0), at(14, 0), at(14, 20), nil); s.Heard != 4 || s.HeardWaiting != 0 || len(s.New) != 3 {
		t.Errorf("after the yes: heard %d, waiting %d, new %+v", s.Heard, s.HeardWaiting, s.New)
	}
}

func TestTheDaysHeardCountForHowRegularAndForBack(t *testing.T) {
	m := newMade(t)
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	now := at(30, 12)
	m.yes("card", "wren", "jay")
	for d := 21; d <= 30; d++ {
		m.visit("live1", "card", at(d, 8))
	}
	m.visit("live1", "wren", at(29, 9))
	for d := 21; d <= 28; d++ {
		m.hear("wren", at(d, 7))
	}
	m.visit("live1", "jay", at(1, 9))
	m.hear("jay", at(30, 7))
	m.hear("owl", at(30, 7))
	m.hear("owl", at(29, 7))
	wren, err := Load(m.st, "wren", now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if wren.Visits != 1 || wren.SeenDays != 9 || wren.WatchedDays != 11 || wren.Regularity != Daily {
		t.Errorf("wren: visits %d, days %d of %d, %q", wren.Visits, wren.SeenDays, wren.WatchedDays, wren.Regularity)
	}
	jay, err := Load(m.st, "jay", now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if jay.BackAfter != 29 || jay.Visits != 1 {
		t.Errorf("jay, heard today after 29 days: %+v", jay.BackAfter)
	}
	// The owl has no yes: its days heard are watched days, and nothing more.
	if owl, err := Load(m.st, "owl", now, time.UTC); err != nil || owl.SeenDays != 0 || owl.BackAfter != 0 {
		t.Errorf("owl: %+v %v", owl, err)
	}
	f, err := LoadFeeder(m.st, now, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Species["owl"]; ok || f.Species["wren"].SeenDays != 9 || f.Species["jay"].BackAfter != 29 {
		t.Errorf("feeder: %+v", f.Species)
	}
}
