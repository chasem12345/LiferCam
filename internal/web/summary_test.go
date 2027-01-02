package web

import (
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

func at(f *fixture, w *Whereabouts, t *testing.T, now time.Time) *httptest.Server {
	t.Helper()
	s := &Server{Store: f.st, Names: names, Loc: f.loc, Now: func() time.Time { return now }}
	if w != nil {
		s.Where = func() Whereabouts { return *w }
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestTheSummarySaysWhatTheDayPageSays(t *testing.T) {
	f := newFixture(t)
	for _, sp := range []string{"card", "wren", "jay"} {
		if err := f.st.SetFeeder(sp, store.AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
	f.visitAt(t, 20, fixtureNow.Add(-24*time.Hour), "card")
	f.hear(t, f.r1, "jay", 3*time.Hour+30*time.Minute) // 13:30 UTC, around sunrise in Oklahoma
	srv := at(f, &Whereabouts{Country: "US", State: "US-OK"}, t, fixtureNow)

	_, day := get(t, srv, "/?day=2026-12-23")
	want(t, "day page", day, `<span class="num">2</span><span class="lbl">Seen</span>`, `<span class="num">3</span><span class="lbl">Detections</span>`, `<span class="num">3</span><span class="lbl">Species</span><span class="note">2 seen, 1 heard</span>`, `href="/summary?from=2026-12-23&amp;to=2026-12-23"`)
	code, body := get(t, srv, "/summary")
	if code != 200 {
		t.Fatal(code)
	}
	want(t, "summary", body, "Wed 23 Dec 2026", `<span class="num">2</span><span class="lbl">Visits counted</span>`, `<span class="num">3</span><span class="lbl">Species</span>`, `<span class="num">1</span><span class="lbl">Times heard</span>`, `<span class="num">3</span><span class="lbl">Detections</span>`,
		"1 more than the day before", "Today is not over yet.", "Northern Cardinal", "Carolina Wren",
		"Carolina Wren<span>first seen on Wed 23 Dec 2026", "Blue Jay<span>first heard on Wed 23 Dec 2026", "Busiest hours", "for the middle of your state",
		"sunrise ", "sunset ", "Dawn chorus", "Blue Jay", "Against sunrise", "First visit: Northern Cardinal")
	if strings.Contains(body, "Visits per day") || strings.Contains(body, "Days watched") {
		t.Error("one day is shown as several")
	}
	if strings.Contains(body, "clip.mkv") {
		t.Error("a replay leaked")
	}
	// The heard jay is in no count of visits: it has a row of its own, heard
	// only, and a line in the dawn chorus.
	if n := strings.Count(body, ">Blue Jay</a>"); n != 2 {
		t.Errorf("Blue Jay is listed %d times", n)
	}
	want(t, "jay row", body, `>Blue Jay</a><i>Sci Blue Jay</i></span>
<span class="pills"><span class="pill heard">heard &times; 1</span></span>`)

	_, body = get(t, srv, "/summary?range=week")
	want(t, "this week", body, "Mon 21 Dec 2026 to Wed 23 Dec 2026", `<span class="num">3</span><span class="lbl">Visits counted</span>`, `<span class="num">2</span><span class="lbl">Days watched</span>`,
		"Seen and heard per day", "seen on 2 days", "The day ", "1 of 1", "Usually first heard", "Earliest against sunrise")
	// The species page counts the same visits.
	_, sp := get(t, srv, "/species?id=card")
	want(t, "species page", sp, `<dd class="seen">2</dd><dt>Visits</dt>`)
	want(t, "summary rows", body, `>Northern Cardinal</a><i>Sci Northern Cardinal</i></span>
<span class="pills"><span class="pill seen">seen &times; 2</span><span class="tag">seen on 2 days</span>`)

	_, list := get(t, srv, "/list")
	want(t, "feeder list", list, `href="/summary"`)
	_, run := get(t, srv, "/?run="+f.r1)
	if strings.Contains(run, "/summary?") {
		t.Error("one run offers a summary of every run")
	}
}

func TestTheSummaryWithNoPlaceSaysWhy(t *testing.T) {
	f := newFixture(t)
	f.hear(t, f.r1, "jay", 0)
	_, body := get(t, at(f, nil, t, fixtureNow), "/summary")
	want(t, "no place", body, "No sunrise or sunset: LiferCam does not know where the feeder is.", "needs to know where the feeder is",
		"2 visits and 1 sound heard are waiting for your check and not counted here.", `<span class="num">0</span><span class="lbl">Visits counted</span>`, `<span class="num">0</span><span class="lbl">Times heard</span>`)
	if strings.Contains(body, `<span class="pill heard">heard &times; 1</span>`) {
		t.Error("a bird heard with no yes has a row")
	}
	if regexp.MustCompile(`sunrise \d`).MatchString(body) {
		t.Error("a sunrise with no place")
	}
	_, body = get(t, at(f, nil, t, fixtureNow), "/summary?range=lastmonth")
	want(t, "no sound", body, "LiferCam was not listening")
}

func TestTheSummaryTakesAnyTwoDatesAndRefusesNonsensePlainly(t *testing.T) {
	f := newFixture(t)
	srv := at(f, nil, t, fixtureNow)
	for q, wants := range map[string]string{
		"from=2026-12-01&to=2026-12-10":   "Tue 1 Dec 2026 to Thu 10 Dec 2026",
		"from=2026-12-10&to=2026-12-01":   "Tue 1 Dec 2026 to Thu 10 Dec 2026",
		"from=2026-12-01":                 "Tue 1 Dec 2026</div>",
		"from=2026-12-20&to=2027-05-01":   "Sun 20 Dec 2026 to Wed 23 Dec 2026",
		"from=1-1-1&to=2026-12-01":        "not a date LiferCam can read",
		"from=0001-01-01&to=2026-12-23":   "Sat 1 Jan 2000 to Wed 23 Dec 2026",
		"from=2027-01-01&to=2027-01-02":   "have not come yet",
		"from=1900-01-01&to=1900-02-01":   "nothing that old",
		"range=fortnight":                 "does not know that choice",
		"range=yesterday":                 "Tue 22 Dec 2026",
		"from=%3Cscript%3E&to=2026-12-01": "not a date",
	} {
		code, body := get(t, srv, "/summary?"+q)
		if code != 200 {
			t.Errorf("%s: %d", q, code)
		}
		want(t, q, body, wants)
		if strings.Contains(body, "<script>") {
			t.Errorf("%s: a script", q)
		}
	}
}

func TestTheNamedRanges(t *testing.T) {
	loc := time.UTC
	for _, c := range []struct{ today, id, from, to string }{
		{"2026-12-23", "week", "2026-12-21", "2026-12-23"},
		{"2026-12-27", "week", "2026-12-21", "2026-12-27"}, // a Sunday ends its week
		{"2026-12-21", "lastweek", "2026-12-14", "2026-12-20"},
		{"2026-12-23", "month", "2026-12-01", "2026-12-23"},
		{"2027-01-05", "lastmonth", "2026-12-01", "2026-12-31"},
		{"2028-03-31", "lastmonth", "2028-02-01", "2028-02-29"},
		{"2027-01-01", "yesterday", "2026-12-31", "2026-12-31"},
		{"2026-12-23", "year", "2026-01-01", "2026-12-23"},
	} {
		today, _ := time.ParseInLocation(dayFormat, c.today, loc)
		from, to, ok := rangeDays(c.id, today)
		if !ok || from.Format(dayFormat) != c.from || to.Format(dayFormat) != c.to {
			t.Errorf("%s on %s: %s to %s", c.id, c.today, from.Format(dayFormat), to.Format(dayFormat))
		}
	}
}

func TestPlainWordsForLengthsAndLists(t *testing.T) {
	for got, want := range map[string]string{
		against(-21*time.Minute, "sunrise"):   "21 minutes before sunrise",
		against(65*time.Minute, "sunset"):     "1 h 5 min after sunset",
		against(0, "sunrise"):                 "at sunrise",
		against(-time.Minute, "sunrise"):      "1 minute before sunrise",
		length(-2 * time.Hour):                "2 h",
		list([]string{"A", "B", "C"}, 4):      "A, B and C",
		list([]string{"A", "B", "C", "D"}, 2): "A, B and 2 more",
		compared(3, 3, 7):                     "the same as the week before",
		compared(1, 13, 26):                   "12 fewer than the 26 days before",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestALongSummaryIsChartedByWeekOrMonthWithFewDates(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	srv := at(f, nil, t, fixtureNow)
	for q, title := range map[string]string{"range=year": "Visits per week", "from=2020-01-01&to=2026-12-23": "Visits per month", "range=month": "Visits per day"} {
		_, body := get(t, srv, "/summary?"+q)
		want(t, q, body, title)
		if n := strings.Count(body, "<text "); n > 4+6 {
			t.Errorf("%s: %d labels under the charts", q, n)
		}
	}
}

type whereSetup struct {
	Setup
	w    *Whereabouts
	fail error
}

func (whereSetup) HasCamera() bool            { return true }
func (whereSetup) NameMin() float64           { return 0.5 }
func (whereSetup) Overview() Overview         { return Overview{} }
func (s whereSetup) Whereabouts() Whereabouts { return *s.w }
func (s whereSetup) SetLocation(a, b string) error {
	if a == "north" {
		return s.fail
	}
	s.w.Latitude, s.w.Longitude = nil, nil
	if a != "" {
		lat, lon := 36.154, -95.992
		s.w.Latitude, s.w.Longitude = &lat, &lon
	}
	return nil
}

type said string

func (s said) Error() string { return string(s) }

func TestTheExactLocationIsTypedOnSettings(t *testing.T) {
	f := newFixture(t)
	w := &Whereabouts{Country: "US", State: "US-OK"}
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Loc: f.loc, Setup: whereSetup{w: w, fail: said("The latitude is a number.")}}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, "Where exactly", `name="latitude" value=""`, "never sent anywhere")

	code, loc, _ := post(t, srv, "/settings/where", url.Values{"latitude": {"36.154"}, "longitude": {"-95.992"}}, nil)
	if code != 303 || loc != "/settings?done=where" || w.Latitude == nil {
		t.Fatal(code, loc)
	}
	_, body = get(t, srv, loc)
	want(t, "saved", body, "Saved. Sunrise and sunset are worked out for that place.", `name="latitude" value="36.154"`, `value="-95.992"`)
	_, body = get(t, srv, "/summary")
	want(t, "summary", body, "for your exact location")

	code, _, body = post(t, srv, "/settings/where", url.Values{"latitude": {"north"}}, nil)
	if code != 400 || !strings.Contains(body, "The latitude is a number.") {
		t.Error(code, body)
	}
	if code, _, _ = post(t, srv, "/settings/where", nil, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 {
		t.Error("another site may set the location:", code)
	}
	if code, loc, _ = post(t, srv, "/settings/where", url.Values{"latitude": {""}, "longitude": {""}}, nil); loc != "/settings?done=nowhere" || w.Latitude != nil {
		t.Error(code, loc)
	}
}

func TestACopyThatOnlyShowsCannotSetTheLocation(t *testing.T) {
	f := newFixture(t)
	if code, _, _ := post(t, f.srv, "/settings/where", url.Values{"latitude": {"1"}, "longitude": {"1"}}, nil); code != 404 {
		t.Error(code)
	}
}

func TestASummaryGivesBirdsOnlyHeardARowAndARibbon(t *testing.T) {
	f := newFixture(t)
	yes(t, f, "card", "jay")
	f.hear(t, f.r1, "jay", time.Hour)
	f.hear(t, f.r1, "jay", 2*time.Hour)
	f.hear(t, f.r1, "card", 3*time.Hour)
	// Held back by the rare-bird rule, and a bird ruled out: no row for either.
	if err := f.st.SaveHeard(f.r1, []store.Heard{{Camera: "feeder", Species: "rare", Start: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
		End: time.Date(2026, 12, 23, 12, 0, 5, 0, time.UTC), Held: true}}); err != nil {
		t.Fatal(err)
	}
	f.hear(t, f.r1, "wren", 4*time.Hour)
	if err := f.st.SetFeeder("wren", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, at(f, oklahoma, t, fixtureNow), "/summary")
	want(t, "summary", body, `<span class="num">1</span><span class="lbl">Visits counted</span>`, `<span class="num">3</span><span class="lbl">Times heard</span>`,
		`>Northern Cardinal</a><i>Sci Northern Cardinal</i></span>
<span class="pills"><span class="pill seen">seen &times; 1</span><span class="pill heard">heard &times; 1</span></span>
<span class="span">10:00 am to 1:00 pm</span>`,
		`>Blue Jay</a><i>Sci Blue Jay</i></span>
<span class="pills"><span class="pill heard">heard &times; 2</span></span>
<span class="span">11:00 am to 12:00 pm</span>`,
		`aria-label="Blue Jay through the day: 0 visits, heard 2 times"`, `<rect class="heard"`)
	// The cardinal, seen, comes before the jay, only heard.
	if strings.Index(body, ">Northern Cardinal</a><i>") > strings.Index(body, ">Blue Jay</a><i>") {
		t.Error("a bird only heard comes before one seen")
	}
	for _, id := range []string{"rare", "wren"} {
		if strings.Contains(body, `href="/species?id=`+id+`"`) {
			t.Errorf("%s has a row", id)
		}
	}
}
