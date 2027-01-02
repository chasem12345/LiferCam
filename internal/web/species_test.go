package web

import (
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/store"
)

// server is the fixture's page with the clock set.
func (f *fixture) server(t *testing.T, now time.Time) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Loc: f.loc, Now: func() time.Time { return now }}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func (f *fixture) visitAt(t *testing.T, id int64, at time.Time, species string) {
	t.Helper()
	tr := core.Track{ID: id, Camera: "feeder", Start: at, End: at.Add(5 * time.Second), Hits: 20, MaxScore: 0.9, Species: species, P: 0.9,
		Shots: []core.Shot{{Time: at, Box: core.Box{0, 0, 50, 80}, FrameW: 100, FrameH: 100, Score: 0.9, Quality: 1, Crop: image.NewRGBA(image.Rect(0, 0, 8, 8))}}}
	if err := f.st.SaveTrack(f.r1, tr, ""); err != nil {
		t.Fatal(err)
	}
	v := core.Visit{ID: "x" + time.Duration(id).String(), Camera: "feeder", Species: species, P: 0.9, Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{id}, Best: tr.Shots[0]}
	if err := f.st.SaveVisit(f.r1, v, true); err != nil {
		t.Fatal(err)
	}
}

var fixtureNow = time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)

func TestTheSpeciesPageShowsWhatTheMarksLeaveCounted(t *testing.T) {
	f := newFixture(t)
	srv := f.server(t, fixtureNow)
	page := func(id string) string {
		t.Helper()
		code, body := get(t, srv, "/species?id="+id)
		if code != 200 {
			t.Fatalf("%s: %d\n%s", id, code, body)
		}
		return body
	}

	// Named but not answered at the feeder: nothing counts yet.
	body := page("card")
	want(t, "before any mark", body, "<h1>Northern Cardinal</h1>", "Sci Northern Cardinal", "No visits yet.")
	if strings.Contains(body, `class="chart"`) {
		t.Error("a chart with nothing to show")
	}

	if err := f.st.SetMark(f.r1, "v1", store.VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	body = page("card")
	want(t, "after Right", body, `<dd class="seen">1</dd><dt>Visits</dt>`, "<dd>1</dd><dt>Days seen</dt>", "Wed 23 Dec 2026, 10:00 am",
		`aria-label="Visits by hour of the day over the last 30 days: 1 visit. Most: 10 am, 1 visit."`,
		"<title>10 am: 1 visit</title>", "<title>11 am: 0 visits</title>", "<title>Wed 23 Dec: 1 visit</title>",
		"<title>Dec 2026: 1 visit</title>", `href="/visit?id=v1&amp;run=`, `<img src="/media/`)

	// Renamed: it counts under its new name and no longer under the old one.
	if err := f.st.SetMark(f.r1, "v1", store.VerdictRenamed, "jay"); err != nil {
		t.Fatal(err)
	}
	want(t, "old name", page("card"), "No visits yet.")
	want(t, "new name", page("jay"), `<dd class="seen">1</dd><dt>Visits</dt>`, "<title>10 am: 1 visit</title>")
	_, list := get(t, srv, "/list")
	want(t, "feeder list", list, `href="/species?id=jay"`, "seen &times; 1")

	if err := f.st.SetMark(f.r1, "v1", store.VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	want(t, "not a bird", page("jay"), "No visits yet.")

	for _, p := range []string{"/species", "/species?id=", "/species?id=nobody"} {
		if code, _ := get(t, srv, p); code != http.StatusNotFound {
			t.Errorf("%s: %d", p, code)
		}
	}
}

func TestTheListAndSpeciesPageSayHowRegular(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	srv := f.server(t, fixtureNow)
	_, list := get(t, srv, "/list")
	if strings.Contains(list, `<span class="tag">`) {
		t.Errorf("a label after one watched day:\n%s", list)
	}
	// Six more watched days, the cardinal on every one.
	for i := range 6 {
		f.visitAt(t, int64(100+i), fixtureNow.AddDate(0, 0, -i-1), "card")
	}
	_, list = get(t, srv, "/list")
	want(t, "list", list, `<span class="pill seen">seen &times; 7</span><span class="tag">Daily</span>`, `href="/species?id=card"`)
	_, body := get(t, srv, "/species?id=card")
	want(t, "species page", body, `<span class="tag good">Daily</span>`, "seen or heard on 7 of the 7 days", `<dd class="seen">7</dd><dt>Visits</dt>`)
}

func TestTodayShowsAChartAndWhoIsBack(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, f.srv, "/")
	want(t, "day", body, "Visits by hour", "<title>10 am: 1 visit</title>", "<title>9 am: 0 visits</title>")
	if strings.Contains(body, "Back after") {
		t.Error("a first visit is not back")
	}
	f.visitAt(t, 100, time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC), "card")
	_, body = get(t, f.srv, "/")
	want(t, "day", body, "Back after 12 days")

	_, body = get(t, f.srv, "/?day=2026-12-01")
	want(t, "empty day", body, "Nothing seen or heard yet.")
	if strings.Contains(body, `class="chart"`) {
		t.Error("a chart with nothing to show")
	}
}

func TestTheVisitPageLinksTheSpecies(t *testing.T) {
	f := newFixture(t)
	_, body := get(t, f.srv, f.visitPage1)
	want(t, "visit page", body, `<h1><a href="/species?id=card">Northern Cardinal</a></h1>`)
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v2"}}.Encode())
	want(t, "unknown bird", body, "<h1>Unknown bird</h1>")
}
