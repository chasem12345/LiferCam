package web

import (
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/store"
)

func csvFile(t *testing.T, srv *httptest.Server, path, name string) [][]string {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		res.Header.Get("Content-Disposition") != `attachment; filename="`+name+`"` {
		t.Fatalf("%s: %d %v", path, res.StatusCode, res.Header)
	}
	text, marked := strings.CutPrefix(string(body), "\uFEFF")
	if !marked {
		t.Errorf("%s does not start with the UTF-8 mark", path)
	}
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func lines(rows [][]string) string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.Join(r, "|"))
	}
	return strings.Join(out, "\n")
}

func TestTheFeederListAndTheDayAreSavedAsFiles(t *testing.T) {
	f := newFixture(t)
	zone := time.FixedZone("CST", -6*3600)
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, zone)
	srv := httptest.NewServer((&Server{Store: f.st, Names: names, Loc: zone, Now: func() time.Time { return now }}).Handler())
	defer srv.Close()
	for _, sp := range []string{"card", "wren"} {
		if err := f.st.SetFeeder(sp, store.AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.SetKept(f.r1, "v1", true); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetMark(f.r1, "v2", store.VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}

	got := lines(csvFile(t, srv, "/list.csv", "lifercam-feeder-list-2026-12-26.csv"))
	for _, w := range []string{
		"common name|scientific name|visits|days seen|most at once|first seen|last seen\n",
		"Northern Cardinal|Sci Northern Cardinal|1|1|2|2026-12-23T04:00:00-06:00|2026-12-23T04:00:09-06:00",
		"Carolina Wren|",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("list file lacks %q:\n%s", w, got)
		}
	}

	got = lines(csvFile(t, srv, "/day.csv?day=2026-12-23", "lifercam-day-2026-12-23.csv"))
	for _, w := range []string{
		"start|end|seconds|common name|scientific name|how sure|most at once|camera|counted|marked|kept|area\n",
		"2026-12-23T04:00:00-06:00|2026-12-23T04:00:09-06:00|9|Northern Cardinal|Sci Northern Cardinal|0.93|2|feeder|yes||yes",
		"|||1|feeder|no|not a bird|no",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("day file lacks %q:\n%s", w, got)
		}
	}
	if n := len(csvFile(t, srv, "/day.csv?day=2026-12-24", "lifercam-day-2026-12-24.csv")); n != 1 {
		t.Errorf("an empty day has %d rows", n)
	}
	if code, _ := get(t, srv, "/day.csv?day=yesterday"); code != 400 {
		t.Errorf("a bad day: %d", code)
	}
	_, body := get(t, srv, "/list")
	want(t, "list", body, `<a href="/list.csv">Save this list as a file</a>`)
	_, body = get(t, srv, "/?day=2026-12-23")
	want(t, "today", body, `<a href="/day.csv?day=2026-12-23&amp;run=">Save this day as a file</a>`)
}

func TestACellCannotBeRunAsAFormula(t *testing.T) {
	for in, out := range map[string]string{"=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@a": "'@a", "\t=1": "'\t=1", "a=b": "a=b", "": ""} {
		if got := safeCell(in); got != out {
			t.Errorf("safeCell(%q) = %q, want %q", in, got, out)
		}
	}
	f := newFixture(t)
	book := fakeBook{fakeNames{"card": `=HYPERLINK("x"), "bird"`}}
	srv := httptest.NewServer((&Server{Store: f.st, Names: book, Loc: time.UTC, Now: func() time.Time { return time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC) }}).Handler())
	defer srv.Close()
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	rows := csvFile(t, srv, "/list.csv", "lifercam-feeder-list-2026-12-26.csv")
	if len(rows) != 2 || rows[1][0] != `'=HYPERLINK("x"), "bird"` || rows[1][5] != "2026-12-23T10:00:00+00:00" {
		t.Errorf("rows %q", rows)
	}
}

func TestEachPictureCanBeSavedUnderAReadableName(t *testing.T) {
	f := newFixture(t)
	page := "/visit?" + url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	_, body := get(t, f.srv, page)
	saves := regexp.MustCompile(`download="([^"]+)">Save</a>`).FindAllStringSubmatch(body, -1)
	if len(saves) != 2 { // under the small picture and in the sighting
		t.Fatalf("save links: %q", saves)
	}
	for _, m := range saves {
		if m[1] != "Northern-Cardinal-2026-12-23-10.00.01.jpg" {
			t.Errorf("file name %q", m[1])
		}
	}
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v2"}}.Encode())
	want(t, "unnamed", body, `download="unnamed-2026-12-23-`)
	if got := fileWord(`Rüppell's "Robin-Chat" / x`); got != "Rüppell-s-Robin-Chat-x" {
		t.Errorf("file word %q", got)
	}
}

func TestAVisitIsKeptForGoodFromItsPage(t *testing.T) {
	f := newFixture(t)
	page := "/visit?" + url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	tagged := `<span class="tag good">kept</span>`
	_, body := get(t, f.srv, page)
	want(t, "before", body, ">Keep for good</button>")
	if strings.Contains(body, tagged) {
		t.Error("tagged before it was kept")
	}
	form := url.Values{"run": {f.r1}, "id": {"v1"}, "keep": {"yes"}, "next": {page}}
	if code, _, _ := post(t, f.srv, "/visit/keep", form, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 {
		t.Errorf("a post from elsewhere: %d", code)
	}
	code, to, _ := post(t, f.srv, "/visit/keep", form, nil)
	if code != 303 || to != page {
		t.Fatalf("keep: %d %s", code, to)
	}
	_, body = get(t, f.srv, page)
	want(t, "kept", body, ">Stop keeping</button>", tagged)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/?day=2026-12-23", "/species?id=card"} {
		_, body = get(t, f.srv, p)
		want(t, p, body, tagged)
	}
	form.Set("keep", "no")
	post(t, f.srv, "/visit/keep", form, nil)
	_, body = get(t, f.srv, page)
	want(t, "stopped", body, ">Keep for good</button>")
	form.Set("keep", "yes")
	form.Set("id", "nothing")
	if code, _, _ = post(t, f.srv, "/visit/keep", form, nil); code != 404 {
		t.Errorf("no such visit: %d", code)
	}
	form.Set("keep", "maybe")
	if code, _, _ = post(t, f.srv, "/visit/keep", form, nil); code != 400 {
		t.Errorf("a choice that is not one: %d", code)
	}
}

func TestNoPageShowsABrokenPictureAfterBirdsNotNamedAreCleared(t *testing.T) {
	f := newFixture(t)
	c, err := f.st.ClearUnnamed(context.Background(), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || c.Pictures == 0 {
		t.Fatalf("cleared %+v, %v", c, err)
	}
	// A sighting that names nothing and is in no visit, too.
	if err := f.st.SaveTrack(f.r1, core.Track{ID: 90, Camera: "feeder", Start: time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC)}, "ignored"); err != nil {
		t.Fatal(err)
	}
	pages := []string{"/?day=2026-12-23", "/check", "/list", "/loose?day=2026-12-23",
		"/visit?" + url.Values{"run": {f.r1}, "id": {"v2"}}.Encode()}
	for _, p := range pages {
		code, body := get(t, f.srv, p)
		if code != 200 {
			t.Fatalf("%s: %d", p, code)
		}
		want(t, p, body)
		if strings.Contains(body, `src=""`) || strings.Contains(body, `href=""`) {
			t.Errorf("%s has an empty address", p)
		}
		for _, m := range mediaLink.FindAllStringSubmatch(body, -1) {
			if code, _ := get(t, f.srv, m[1]); code != 200 {
				t.Errorf("%s shows %s, which gives %d", p, m[1], code)
			}
		}
	}
	_, body := get(t, f.srv, pages[4])
	if strings.Contains(body, "<img") {
		t.Error("the cleared visit still shows a picture")
	}
}
