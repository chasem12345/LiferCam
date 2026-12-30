package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestACheckCardShowsItsPicturesInOneRow(t *testing.T) {
	f := newFixture(t)
	_, body := get(t, f.srv, "/check")
	want(t, "check page", body, `.pics { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr))`, "aspect-ratio: 1", `<div class="pics">`)
	if strings.Contains(body, "flex-direction: column; gap: 6px") {
		t.Error("the pictures are still stacked")
	}
}

var namesSrc = regexp.MustCompile(`<script src="(/names\.js\?v=[0-9a-f]+)" defer></script>`)

func TestNamesAreServedOnceAndNotInsideThePages(t *testing.T) {
	f := newFixture(t)
	var src string
	for _, p := range []string{"/check", f.visitPage1} {
		_, body := get(t, f.srv, p)
		m := namesSrc.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s loads no names", p)
		}
		src = m[1]
		want(t, p, body, `<input type="text" name="typed" list="names"`, `<datalist id="names"></datalist>`)
		if strings.Contains(body, "<option") {
			t.Errorf("%s still carries the names", p)
		}
	}
	resp, err := http.Get(f.srv.URL + src)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	etag := resp.Header.Get("ETag")
	if resp.StatusCode != 200 || etag == "" || !strings.Contains(resp.Header.Get("Cache-Control"), "max-age=31536000") ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("names: %d %v", resp.StatusCode, resp.Header)
	}
	req, _ := http.NewRequest("GET", f.srv.URL+src, nil)
	req.Header.Set("If-None-Match", etag)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Errorf("a kept copy was sent again: %d", resp.StatusCode)
	}
	_, js := get(t, f.srv, src)
	want(t, "names", js, `"Blue Jay"`, `"Carolina Wren"`, `"Northern Cardinal"`, `"Painted Bunting"`)
}

func TestOnlyTheSpeciesOfThisPlaceAreSuggested(t *testing.T) {
	f := newFixture(t)
	book := newNameBook(map[string]nameEntry{
		"card": {Common: "Northern Cardinal"}, "wren": {Common: "Carolina Wren"},
		"jay": {Common: "Blue Jay"}, "evil": {Common: `</script><b>"`},
	})
	var place []string
	s := &Server{Store: f.st, Names: book, Suggest: func() []string { return place }}
	if got := strings.Join(s.suggestions(), ","); !strings.Contains(got, "Northern Cardinal") || len(s.suggestions()) != 4 {
		t.Errorf("an empty answer must offer every name: %q", got)
	}
	all := s.namesURL()
	place = []string{"wren", "card", "wren", "nobody"}
	if got := strings.Join(s.suggestions(), ","); got != "Carolina Wren,Northern Cardinal" {
		t.Errorf("suggestions %q", got)
	}
	if s.namesURL() == all {
		t.Error("the address did not change with the names")
	}
	place = []string{"evil"}
	body, _ := namesScript(s.suggestions())
	if strings.Contains(string(body), "</script>") {
		t.Errorf("a name is not escaped: %s", body)
	}
	// A name that is not suggested can still be typed.
	place = []string{"wren"}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	code, _, _ := post(t, srv, "/visit/mark", url.Values{"run": {f.r1}, "id": {"v1"}, "verdict": {"renamed"}, "to": {"typed"}, "typed": {"blue jay"}}, nil)
	if code != http.StatusSeeOther || f.eff(t, f.r1, "v1").Species != "jay" {
		t.Errorf("typing a name that is not suggested: %d", code)
	}
}

func TestAnAnswerOnCheckCanBeUndone(t *testing.T) {
	f := newFixture(t)
	undoForm := regexp.MustCompile(`action="/check/undo"><input type="hidden" name="id" value="(\d+)"><input type="hidden" name="next" value="([^"]*)"`)
	answer := func(path string, form url.Values) (landing, body, id string) {
		t.Helper()
		form.Set("next", "/check")
		code, loc, b := post(t, f.srv, path, form, nil)
		if code != http.StatusSeeOther {
			t.Fatalf("%s: %d\n%s", path, code, b)
		}
		_, body = get(t, f.srv, loc)
		m := undoForm.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no Undo on %s:\n%s", loc, body)
		}
		if m[2] != "/check" {
			t.Errorf("the actions on %s lead back to %q", loc, m[2])
		}
		return loc, body, m[1]
	}
	undo := func(id string) string {
		t.Helper()
		code, loc, b := post(t, f.srv, "/check/undo", url.Values{"id": {id}, "next": {"/check"}}, nil)
		if code != http.StatusSeeOther {
			t.Fatalf("undo: %d\n%s", code, b)
		}
		_, body := get(t, f.srv, loc)
		return body
	}

	loc, body, id := answer("/check/no", url.Values{"species": {"wren"}, "kind": {"new"}, "to": {"jay"}, "never": {"1"}})
	want(t, "after no", body, "Renamed 1 visit of Carolina Wren to Blue Jay. Carolina Wren will never be named here.")
	_, again := get(t, f.srv, loc) // a reload keeps the line
	want(t, "after a reload", again, "Renamed 1 visit of Carolina Wren", "Undo")
	body = undo(id)
	want(t, "after undo", body, "Undone. 1 visit is back as before.", "Carolina Wren?")
	if e := f.eff(t, f.r2, "v1"); e.Mark != nil || e.Species != "wren" || !e.Waiting {
		t.Errorf("not put back: %+v", e)
	}
	if fe, _ := f.st.Feeder(); len(fe) != 0 {
		t.Errorf("feeder answers left behind: %+v", fe)
	}
	_, body = get(t, f.srv, loc)
	if strings.Contains(body, `action="/check/undo"`) {
		t.Error("an undone change still offers Undo")
	}
	if code, _, b := post(t, f.srv, "/check/undo", url.Values{"id": {id}}, nil); code != http.StatusBadRequest || !strings.Contains(b, "already undone") {
		t.Errorf("a second undo: %d", code)
	}

	_, body, id = answer("/check/yes", url.Values{"species": {"card"}, "kind": {"new"}})
	want(t, "after yes", body, "Yes, Northern Cardinal comes here.")
	want(t, "after undoing yes", undo(id), "Undone.", "Northern Cardinal?")
	if e := f.eff(t, f.r1, "v1"); e.Counted {
		t.Errorf("still counted: %+v", e)
	}

	_, body, id = answer("/check/yes", url.Values{"species": {"rare"}, "kind": {"doubtful"}})
	want(t, "after confirming", body, "Confirmed 1 visit of Painted Bunting.")
	want(t, "after undoing that", undo(id), "Painted Bunting?")
	if e := f.eff(t, f.r2, "v2"); e.Mark != nil || e.Species != "" {
		t.Errorf("not put back: %+v", e)
	}
}

func TestTheCameraIsNamedOnlyWhenThereAreSeveral(t *testing.T) {
	f := newFixture(t)
	_, day := get(t, f.srv, "/")
	_, visit := get(t, f.srv, f.visitPage1)
	if strings.Contains(day, "· feeder</span>") || strings.Contains(visit, "· feeder\n") {
		t.Error("one camera, yet it is named")
	}
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, f.loc)
	if err := f.st.SaveVisit(f.r1, core.Visit{ID: "v7", Camera: "porch", Species: "jay", P: 0.9, Start: at, End: at, Count: 1}, true); err != nil {
		t.Fatal(err)
	}
	_, day = get(t, f.srv, "/")
	want(t, "day with two cameras", day, "· porch</span>", "· feeder</span>")
	_, visit = get(t, f.srv, f.visitPage1)
	want(t, "visit on a day with two cameras", visit, "· feeder")
}
