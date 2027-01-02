package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lifercam/internal/about"
	"lifercam/internal/store"
)

func TestTheTypicalHoursInWords(t *testing.T) {
	for _, c := range []struct {
		from, to  int
		rise, set float64
		want      string
	}{
		{7, 9, 6.5, 19, "Early riser: busiest 7 to 9 am."},
		{9, 11, 6.5, 19, "Busiest in the morning, 9 to 11 am."},
		{11, 14, 6.5, 19, "Busiest around midday, 11 am to 2 pm."},
		{13, 16, 6.5, 19, "Busiest in the afternoon, 1 to 4 pm."},
		{15, 17, 7.5, 17.4, "Comes late in the day: 3 to 5 pm."},
		{7, 17, 7.5, 17.4, "Comes all through the day: 7 am to 5 pm."},
		{4, 5, 6.5, 19, "Comes before sunrise: 4 to 5 am."},
		{21, 24, 6.5, 19, "Comes after sunset: 9 pm to midnight."},
		{12, 13, 0, 0, "Busiest noon to 1 pm."},
	} {
		if got := typicalLine(c.from, c.to, c.rise, c.set); got != c.want {
			t.Errorf("%d to %d: %q, want %q", c.from, c.to, got, c.want)
		}
	}
}

func TestTheSeasonLabel(t *testing.T) {
	year := func(months ...time.Month) SpeciesMonths {
		m := SpeciesMonths{Area: "Oklahoma", Records: 500}
		for i := range m.Has {
			m.Has[i], m.Share[i] = true, 0.0001 // under 4% of the busiest
		}
		for _, mm := range months {
			m.Share[mm-1] = 0.01
		}
		return m
	}
	for _, c := range []struct {
		m    SpeciesMonths
		want string
	}{
		{year(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12), "Here all year"},
		{year(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11), "Here all year"},
		{year(4, 5, 6, 7, 8), "Summer visitor, Apr to Aug"},
		{year(11, 12, 1, 2, 3), "Winter visitor, Nov to Mar"},
		{year(4, 5, 9, 10), "Passes through, Apr to May and Sep to Oct"},
		{year(5), "Passes through, May"},
		{year(9, 10, 11, 12, 1, 2, 3, 4, 5, 6), "Here most of the year, Sep to Jun"},
		{year(1, 4, 9), "Comes and goes: Jan, Apr, Sep"},
	} {
		if got := season(c.m); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	rare := year(5)
	rare.Records = 29
	if got := season(rare); got != "Too rare in Oklahoma to tell when it comes." {
		t.Error(got)
	}
	gap := year(5)
	gap.Has[0] = false
	if got := season(gap); got != "" {
		t.Error("a month without counts:", got)
	}
}

func TestTheSparkline(t *testing.T) {
	s := newSparkline([sparkDays]int{0, 2, 4, 0, 0, 0, 1})
	if s.Points != "2,20 15,11 28,2 42,20 55,20 68,20 82,16" || s.LastX != "82" || s.LastY != "16" ||
		s.Label != "Visits a day, last 7 days: 0, 2, 4, 0, 0, 0, 1." {
		t.Errorf("%+v", s)
	}
	if s := newSparkline([sparkDays]int{}); !strings.HasPrefix(s.Points, "2,20 ") {
		t.Error(s.Points)
	}
	days := newLastDays(fixtureNow, time.UTC)
	for _, ago := range []int{0, 0, 6, 7, -1} {
		days.add("card", fixtureNow.AddDate(0, 0, -ago))
	}
	if got := days.seen["card"]; got != [sparkDays]int{1, 0, 0, 0, 0, 0, 2} {
		t.Error(got)
	}
}

func TestTheSpeciesPageSaysWhenItComesAndTheListDrawsItsWeek(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	srv := f.server(t, fixtureNow)
	_, body := get(t, srv, "/species?id=card")
	if strings.Contains(body, "Busiest") {
		t.Error("typical hours from one visit")
	}
	for i := range 9 {
		f.visitAt(t, int64(200+i), time.Date(2026, 12, 20, 9, i, 0, 0, time.UTC), "card")
	}
	// No place is set, so only the hours are said.
	_, body = get(t, srv, "/species?id=card")
	want(t, "species page", body, "Busiest 9 to 10 am.")

	_, list := get(t, srv, "/list")
	want(t, "list", list, `data-find="northern cardinal sci northern cardinal">`, `<svg class="spark"`,
		`aria-label="Visits a day, last 7 days: 0, 0, 0, 9, 0, 0, 1."`, `id="find"`, `<p class="empty" id="nomatch" hidden>`)
	_, list = get(t, srv, "/list?q=zzz")
	want(t, "nothing found", list, `data-find="northern cardinal sci northern cardinal" hidden>`, `<p class="empty" id="nomatch">No species matches that.</p>`)
}

func TestTheSpeciesPageFoldsTheSectionsAndMarksTheMonth(t *testing.T) {
	months := func(string) (SpeciesMonths, bool) {
		m := SpeciesMonths{Area: "Oklahoma", Records: 100}
		for i := range m.Has {
			m.Has[i], m.Share[i] = true, 0.02
		}
		return m, true
	}
	f, dir := newFixture(t), t.TempDir()
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	lib := about.New(about.Options{Dir: dir, Version: "1", Transport: &noNet{}})
	t.Cleanup(lib.Close)
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Loc: f.loc, About: lib, Months: months}).Handler())
	t.Cleanup(srv.Close)
	url := "https://en.wikipedia.org/wiki/Northern_cardinal"
	keepAbout(t, dir, "card", about.Entry{Wikipedia: about.Article{Text: "A bird.", URL: url},
		Sections: about.Sections{Article: url, List: []about.Section{{Heading: "Diet", Text: "Seeds <i>and</i> fruit."}}}})
	_, body := get(t, srv, "/species?id=card")
	want(t, "species page", body, `<details class="wiki"><summary class="linkish">Diet</summary><p>Seeds &lt;i&gt;and&lt;/i&gt; fruit.</p></details>`,
		"of some of its sections, cut short.", `<p class="season">Here all year</p>`, `class="nowname"`, "Shaded: this month.",
		"at this feeder: 1 visit", "At this feeder: visits and times heard")
}
