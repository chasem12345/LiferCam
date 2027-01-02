package web

import (
	"strings"
	"testing"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
	"lifercam/internal/sun"
)

var oklahoma = &Whereabouts{Country: "US", State: "US-OK"}

// riseOn is sunrise where the fixture's feeder is.
func riseOn(t *testing.T, day time.Time) time.Time {
	t.Helper()
	where, _ := sunPlace(*oklahoma)
	return where.SunOn(day, time.UTC).Rise
}

func yes(t *testing.T, f *fixture, species ...string) {
	t.Helper()
	for _, sp := range species {
		if err := f.st.SetFeeder(sp, store.AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
}

// card is the part of the page from the heading to the end of its card.
func card(t *testing.T, body, heading string) string {
	t.Helper()
	_, after, ok := strings.Cut(body, "<h2>"+heading+"</h2>")
	if !ok {
		t.Fatalf("no %q in the page", heading)
	}
	part, _, _ := strings.Cut(after, "</section>")
	return part
}

// since is how long after the fixture's 10:00 a time is.
func since(at time.Time) time.Duration {
	return at.Sub(time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC))
}

func TestTheDayPageTellsTheDawnChorusInTheOrderItStarted(t *testing.T) {
	f := newFixture(t)
	yes(t, f, "card", "wren", "jay")
	rise := riseOn(t, fixtureNow)
	f.visitAt(t, 20, rise.Add(-12*time.Minute), "card")
	f.hear(t, f.r1, "jay", since(rise.Add(-20*time.Minute)))
	f.hear(t, f.r1, "jay", since(rise.Add(5*time.Minute)))
	f.hear(t, f.r1, "card", since(rise))                                     // seen before this
	f.hear(t, f.r1, "rare", since(rise.Add(stats.DayDawnAfter+time.Minute))) // too late
	f.hear(t, f.replay, "rare", since(rise.Add(10*time.Minute)))             // a replay

	_, body := get(t, at(f, oklahoma, t, fixtureNow), "/?day=2026-12-23")
	dawn := card(t, body, "Dawn chorus")
	want(t, "dawn", dawn, `heard">heard</span><span class="dim">20 min before sunrise`, `seen">seen</span><span class="dim">12 min before sunrise`, "min after sunrise",
		`href="/summary?from=2026-12-23&amp;to=2026-12-23">Summary of this day<`)
	jay, cardinal, wren := strings.Index(dawn, "Blue Jay"), strings.Index(dawn, "Northern Cardinal"), strings.Index(dawn, "Carolina Wren")
	if jay < 0 || jay > cardinal || cardinal > wren {
		t.Error("not in the order they started:", dawn)
	}
	if strings.Contains(dawn, "Painted Bunting") || strings.Count(dawn, "<li>") != 3 {
		t.Error("wrong birds:", dawn)
	}

	// A species ruled out at the feeder is not in it.
	if err := f.st.SetFeeder("jay", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	_, body = get(t, at(f, oklahoma, t, fixtureNow), "/?day=2026-12-23")
	if strings.Contains(card(t, body, "Dawn chorus"), "Blue Jay") {
		t.Error("a ruled-out bird sings")
	}
}

func TestAQuietOrEarlyDawnSaysSoInOneLine(t *testing.T) {
	f := newFixture(t)
	from := riseOn(t, fixtureNow).Add(-stats.DayDawnBefore)
	for _, c := range []struct {
		what, path, want string
		now              time.Time
		where            *Whereabouts
	}{
		{"before it", "/?day=2026-12-23", "The dawn chorus starts around " + from.Format(clockFmt) + ".", from.Add(-time.Hour), oklahoma},
		{"during it", "/?day=2026-12-23", "No bird has been seen or heard around sunrise yet.", from.Add(time.Minute), oklahoma},
		{"a quiet one", "/?day=2026-12-01", "No bird was seen or heard around sunrise.", fixtureNow, oklahoma},
		{"no place", "/?day=2026-12-23", "needs to know where the feeder is", fixtureNow, nil},
	} {
		_, body := get(t, at(f, c.where, t, c.now), c.path)
		want(t, c.what, card(t, body, "Dawn chorus"), c.want)
	}
	srv := at(f, oklahoma, t, fixtureNow)
	for _, path := range []string{"/?day=2026-12-30", "/?run=" + f.r1} {
		if _, body := get(t, srv, path); strings.Contains(body, "<h2>Dawn chorus</h2>") {
			t.Error("a dawn chorus on", path)
		}
	}
}

func TestALongDawnChorusIsCutAtEight(t *testing.T) {
	f := newFixture(t)
	rise := riseOn(t, fixtureNow)
	for i := range 11 {
		yes(t, f, "bird"+string(rune('a'+i)))
		f.hear(t, f.r1, "bird"+string(rune('a'+i)), since(rise.Add(time.Duration(i)*time.Minute)))
	}
	_, body := get(t, at(f, oklahoma, t, fixtureNow), "/?day=2026-12-23")
	dawn := card(t, body, "Dawn chorus")
	if n := strings.Count(dawn, "<li>"); n != 8 {
		t.Error(n, "rows")
	}
	want(t, "dawn", dawn, "3 more in the summary of this day")
}

func TestTheDayPageHighlights(t *testing.T) {
	f := newFixture(t)
	yes(t, f, "card", "wren", "rare")
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	id := int64(20)
	add := func(at time.Time, species string) {
		f.visitAt(t, id, at, species)
		id++
	}
	for back := 1; back <= 9; back++ {
		add(day.AddDate(0, 0, -back).Add(9*time.Hour), "card")
	}
	add(day.AddDate(0, 0, -2).Add(9*time.Hour), "wren")
	add(day.Add(7*time.Hour+12*time.Minute), "card")
	add(day.Add(10*time.Hour+30*time.Minute), "card")

	srv := at(f, nil, t, fixtureNow)
	_, body := get(t, srv, "/?day=2026-12-23")
	want(t, "highlights", body, "<dt>First bird</dt><dd>Northern Cardinal</dd>", "at 7:12 am",
		"<dt>Busiest hour</dt><dd>10 am to 11 am</dd>", "2 visits",
		"<dt>Rarest visitor</dt><dd>Carolina Wren</dd>", "seen on 2 of 10 days")

	add(day.Add(11*time.Hour), "rare")
	_, body = get(t, srv, "/?day=2026-12-23")
	want(t, "new", body, "<dt>New to the feeder</dt><dd>Painted Bunting</dd>")
	if strings.Contains(body, "Rarest visitor") {
		t.Error("a new bird and a rarest one")
	}
	if _, body = get(t, srv, "/?day=2026-12-01"); strings.Contains(body, "First bird") {
		t.Error("highlights of nothing")
	}
}

func TestSunShadingStandsAtTheSunsTimes(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		t    time.Time
		want float64
	}{
		{day.Add(-time.Hour), 0}, {day, 0}, {day.Add(6 * time.Hour), 0.25}, {day.Add(18 * time.Hour), 0.75}, {day.Add(25 * time.Hour), 1},
	} {
		if got := clockShare(day, c.t); got != c.want {
			t.Errorf("%s: %v", c.t, got)
		}
	}
	d := &daySun{Rise: 0.25, Set: 0.75, RiseAt: day.Add(6 * time.Hour), SetAt: day.Add(18 * time.Hour), kind: sun.Normal}
	c := hourChart("x", [24]int{7: 1}, nil)
	c.shade(d)
	if len(c.Night) != 2 || c.Night[0] != (span{"0.00%", "25.00%"}) || c.Night[1] != (span{"75.00%", "25.00%"}) {
		t.Error("night", c.Night)
	}
	if len(c.Suns) != 2 || c.Suns[0] != (mark{"25.00%", "Sunrise 6:00 am"}) || c.Suns[1] != (mark{"75.00%", "Sunset 6:00 pm"}) {
		t.Error("lines", c.Suns)
	}
	if n := (&daySun{kind: sun.AlwaysDown}).night(); len(n) != 1 || n[0] != (span{"0.00%", "100.00%"}) {
		t.Error("polar night", n)
	}
	if (&daySun{kind: sun.AlwaysUp}).night() != nil {
		t.Error("night under the midnight sun")
	}
	var none *daySun
	c = hourChart("x", [24]int{7: 1}, nil)
	c.shade(none)
	if c.Night != nil || c.Suns != nil {
		t.Error("shaded with no place")
	}
}

func TestTheHourChartsShowTheSun(t *testing.T) {
	f := newFixture(t)
	yes(t, f, "card")
	srv := at(f, oklahoma, t, fixtureNow)
	for _, path := range []string{"/?day=2026-12-23", "/species?id=card", "/summary"} {
		_, body := get(t, srv, path)
		want(t, path, body, `<rect class="night" x="0.00%"`, `<line class="sunline"`, "<title>Sunrise ", "<title>Sunset ")
	}
	if _, body := get(t, srv, "/summary?range=week"); strings.Contains(body, `class="night"`) || strings.Contains(body, `<svg class="ribbon"`) {
		t.Error("several days shaded as one")
	}
}

func TestARibbonHasAMarkEachOrBinsWhenCrowded(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	times := func(n int) []time.Time {
		out := make([]time.Time, n)
		for i := range out {
			out[i] = day.Add(7*time.Hour + time.Duration(i)*time.Second)
		}
		return out
	}
	got := ribbonMarks(day, times(100), times(50), true)
	if len(got) != 150 || got[0].Title != "7:00 am, seen" || got[100].Title != "7:00 am, heard" || got[0].Y == got[100].Y {
		t.Fatal(len(got), got[0], got[100])
	}
	got = ribbonMarks(day, times(100), []time.Time{day.Add(23*time.Hour + 59*time.Minute)}, true)
	if len(got) != 101 {
		t.Fatal(len(got))
	}
	// 151 detections: one bin for each quarter of an hour that has any.
	got = ribbonMarks(day, times(100), times(51), true)
	if len(got) != 2 || got[0].Title != "7:00 am to 7:15 am: 100 seen" || got[1].Title != "7:00 am to 7:15 am: 51 heard" {
		t.Fatal(got)
	}
	if got[0].X != "29.17%" || got[0].W != "1.04%" || got[0].Opacity != "1.00" {
		t.Error(got[0])
	}
}

func TestAOneDaySummaryHasARibbonForEachSpecies(t *testing.T) {
	f := newFixture(t)
	yes(t, f, "card", "wren")
	f.hear(t, f.r1, "card", time.Hour)
	srv := at(f, oklahoma, t, fixtureNow)
	_, body := get(t, srv, "/summary")
	want(t, "ribbons", body, "Heard (lower marks)", `aria-label="Northern Cardinal through the day: 1 visit, heard 1 time"`,
		"<title>10:00 am, seen</title>", "<title>11:00 am, heard</title>", `class="dawnshade"`, `<a href="/summary" class="on" aria-current="page">`)
	if n := strings.Count(body, `aria-label="Carolina Wren through the day`); n != 1 {
		t.Error(n, "strips for the wren")
	}
}
