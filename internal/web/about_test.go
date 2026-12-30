package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/about"
)

// noNet stands where the two sites would be: it counts and answers nothing.
type noNet struct{ n atomic.Int32 }

func (t *noNet) RoundTrip(*http.Request) (*http.Response, error) {
	t.n.Add(1)
	return nil, errors.New("no network in a test")
}

// keep writes what an earlier fetch would have left.
func keepAbout(t *testing.T, dir, id string, e about.Entry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"about.json": raw, "photo-7.jpg": []byte("picture")} {
		if err := os.WriteFile(filepath.Join(dir, id, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func aboutServer(t *testing.T, on bool, months func(string) (SpeciesMonths, bool)) (*httptest.Server, string, *noNet) {
	t.Helper()
	f := newFixture(t)
	dir, net := t.TempDir(), &noNet{}
	lib := about.New(about.Options{Dir: dir, Version: "1", On: on, Transport: net})
	t.Cleanup(lib.Close)
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Loc: f.loc, About: lib, Months: months}).Handler())
	t.Cleanup(srv.Close)
	return srv, dir, net
}

func TestTheSpeciesPageShowsWhatWasFetchedWithItsCredit(t *testing.T) {
	srv, dir, net := aboutServer(t, false, nil)
	_, body := get(t, srv, "/species?id=card")
	for _, not := range []string{"Reference photo", "From Wikipedia", "Getting the text", `http-equiv="refresh"`} {
		if strings.Contains(body, not) {
			t.Errorf("with nothing kept the page says %q", not)
		}
	}

	now := time.Now()
	keepAbout(t, dir, "card", about.Entry{
		Wikipedia: about.Article{Source: about.Source{Checked: now}, Text: `A red <script>bird</script>.`, URL: "https://en.wikipedia.org/wiki/Northern_cardinal"},
		INat: about.Photos{Source: about.Source{Checked: now}, Photos: []about.Photo{{ID: 7, File: "photo-7.jpg", License: "cc-by",
			Attribution: "(c) \nAnn <b>Lee</b>, some rights reserved (CC BY)", PageURL: "https://www.inaturalist.org/photos/7"}}},
	})
	_, body = get(t, srv, "/species?id=card")
	want(t, "species page", body, "About this bird", "Reference photo. (c) Ann &lt;b&gt;Lee&lt;/b&gt;, some rights reserved (CC BY)",
		`href="https://creativecommons.org/licenses/by/4.0/"`, ">CC BY 4.0</a>", "via iNaturalist", `href="https://www.inaturalist.org/photos/7"`,
		"A red &lt;script&gt;bird&lt;/script&gt;.", "From Wikipedia, ", ">CC BY-SA 4.0</a>",
		`href="https://en.wikipedia.org/wiki/Northern_cardinal"`, `src="/about/photo?id=card&amp;photo=7"`, "At your feeder")
	if strings.Contains(body, "<script>bird") {
		t.Error("outside text went into the page as markup")
	}
	code, data := get(t, srv, "/about/photo?id=card&photo=7")
	if code != 200 || data != "picture" {
		t.Errorf("photo: %d %q", code, data)
	}
	for _, p := range []string{"/about/photo?id=card&photo=8", "/about/photo?id=..&photo=7", "/about/photo?id=card&photo=x"} {
		if code, _ := get(t, srv, p); code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
	if net.n.Load() != 0 {
		t.Error("asked the sites with the setting off")
	}
}

func TestAFirstOpenAsksInTheBackgroundAndThePageDoesNotWait(t *testing.T) {
	srv, _, net := aboutServer(t, true, nil)
	code, body := get(t, srv, "/species?id=card")
	if code != 200 {
		t.Fatal(code)
	}
	want(t, "first open", body, "Getting the text and photos", `http-equiv="refresh"`)
	for range 800 {
		if _, body = get(t, srv, "/species?id=card"); !strings.Contains(body, "Getting the text") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Contains(body, "Getting the text") || strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("the page goes on reloading after a failure")
	}
	if n := net.n.Load(); n != 2 {
		t.Errorf("%d requests, want one to each site", n)
	}
	// A page nobody has a species for asks nothing.
	get(t, srv, "/species?id=nobody")
	if net.n.Load() != 2 {
		t.Error("asked about an unknown id")
	}
}

func TestTheMonthsChartShowsTheShareOfRecords(t *testing.T) {
	months := func(id string) (SpeciesMonths, bool) {
		m := SpeciesMonths{Area: "Oklahoma", Credit: []string{"Counts from somewhere."}, LicenseURL: "https://creativecommons.org/licenses/by/4.0/"}
		for i := range m.Has {
			m.Has[i] = i != 11
		}
		switch id {
		case "card":
			m.Share[0], m.Share[4] = 0.01, 0.04
		case "jay":
		default:
			return SpeciesMonths{}, false
		}
		return m, true
	}
	srv, _, _ := aboutServer(t, false, months)
	_, body := get(t, srv, "/species?id=card")
	want(t, "chart", body, "Around in Oklahoma by month", "<title>January: 1.0%</title>", "<title>May: 4.0%</title>",
		"<title>February: none</title>", "<title>December: no counts</title>", "Tallest: 4.0% in May.", "1 month has no counts.",
		"Where these counts come from", "Counts from somewhere.")
	_, body = get(t, srv, "/species?id=jay")
	want(t, "never recorded", body, "No records of this species in Oklahoma in the counts.")

	// No place set: no chart.
	srv, _, _ = aboutServer(t, false, func(string) (SpeciesMonths, bool) { return SpeciesMonths{}, false })
	if _, body = get(t, srv, "/species?id=card"); strings.Contains(body, "by month</h2>") {
		t.Error("a chart with no place")
	}
}

type aboutSetup struct {
	emptySetup
	on  bool
	set []bool
}

func (a *aboutSetup) Overview() Overview { return Overview{SpeciesInfo: a.on} }
func (a *aboutSetup) SetSpeciesInfo(on bool) error {
	a.on, a.set = on, append(a.set, on)
	return nil
}

func TestTheSwitchAboutTheBirds(t *testing.T) {
	f := newFixture(t)
	s := &aboutSetup{on: true}
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Setup: s}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, "About the birds", `name="speciesinfo" value="on" checked`,
		"They see the species' name and this box's internet address.")

	if code, _, _ := post(t, srv, "/settings/about", nil, map[string]string{"Origin": "http://evil.example"}); code != 403 {
		t.Errorf("another site: %d", code)
	}
	if code, _, _ := post(t, srv, "/settings/about", url.Values{"speciesinfo": {"yes"}}, nil); code != 400 {
		t.Errorf("a strange value: %d", code)
	}
	if len(s.set) != 0 {
		t.Fatal(s.set)
	}
	code, to, _ := post(t, srv, "/settings/about", url.Values{}, nil)
	if code != 303 || to != "/settings?done=nospeciesinfo" || s.on {
		t.Errorf("off: %d %s %v", code, to, s.on)
	}
	code, to, _ = post(t, srv, "/settings/about", url.Values{"speciesinfo": {"on"}}, nil)
	if code != 303 || to != "/settings?done=speciesinfo" || !s.on {
		t.Errorf("on: %d %s %v", code, to, s.on)
	}
}
