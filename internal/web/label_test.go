package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"lifercam/internal/store"
)

// The fixture's closed live visits with a picture: run 1's v1 (cardinal, 93%)
// and v2 (unnamed), and run 2's v2 (unnamed). Run 2's v1 is still going on.

func TestTheLabelPage(t *testing.T) {
	f := newFixture(t)
	code, body := get(t, f.srv, "/label")
	if code != 200 {
		t.Fatalf("label page: %d\n%s", code, body)
	}
	// One of the unsure ones comes first.
	want(t, "label page", body, "0 labelled today, 0 in total", "Unknown bird", "Another bird", "Not a bird", "Can't tell", "Skip", "/media/")
	if strings.Contains(body, "Undo the last one") {
		t.Error("undo is offered with nothing to undo")
	}
	_, body = get(t, f.srv, "/check")
	want(t, "check page", body, `href="/label"`)

	// The named one, asked for by name.
	_, body = get(t, f.srv, "/label?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode())
	want(t, "label page for a named visit", body, "Right: Northern Cardinal", "93% sure", `value="wren"`, `data-key="2"`)
}

func TestEachLabelButtonWritesItsMark(t *testing.T) {
	for _, c := range []struct {
		form             url.Values
		verdict, species string
		counted          bool
	}{
		{url.Values{"verdict": {"right"}}, store.VerdictRight, "", true},
		{url.Values{"verdict": {"renamed"}, "to": {"wren"}}, store.VerdictRenamed, "wren", true},
		{url.Values{"verdict": {"renamed"}, "to": {"typed"}, "typed": {"blue jay"}}, store.VerdictRenamed, "jay", true},
		{url.Values{"verdict": {"notbird"}}, store.VerdictNotBird, "", false},
		{url.Values{"verdict": {"unclear"}}, store.VerdictUnclear, "", false},
	} {
		f := newFixture(t)
		c.form.Set("run", f.r1)
		c.form.Set("id", "v1")
		code, loc, body := post(t, f.srv, "/label/mark", c.form, nil)
		if code != http.StatusSeeOther || loc != "/label" {
			t.Fatalf("%v: %d %q %s", c.form, code, loc, body)
		}
		m, ok, err := f.st.MarkOf(f.r1, "v1")
		if err != nil || !ok || m.Verdict != c.verdict || m.Species != c.species {
			t.Errorf("%v: mark %+v %v %v", c.form, m, ok, err)
		}
		if e := f.eff(t, f.r1, "v1"); e.Counted != c.counted {
			t.Errorf("%v: counted %v", c.form, e.Counted)
		}
		_, body = get(t, f.srv, "/label")
		want(t, "the next one", body, "1 labelled today, 1 in total", "Undo the last one")

		// Undo, and the same sighting is shown again.
		code, loc, _ = post(t, f.srv, "/label/undo", url.Values{}, nil)
		if code != http.StatusSeeOther || !strings.Contains(loc, "id=v1") || !strings.Contains(loc, f.r1) {
			t.Fatalf("undo: %d %q", code, loc)
		}
		if e := f.eff(t, f.r1, "v1"); e.Mark != nil || e.Species != "card" || e.Counted {
			t.Errorf("after undo: %+v", e)
		}
	}
}

func TestAnUnclearLabelOnTheOtherPages(t *testing.T) {
	f := newFixture(t)
	_, before := get(t, f.srv, "/")
	post(t, f.srv, "/label/mark", url.Values{"run": {f.r1}, "id": {"v1"}, "verdict": {"unclear"}}, nil)
	_, after := get(t, f.srv, "/")
	want(t, "day page", after, `<span class="num">0</span><span class="lbl">Visits seen</span>`, "3 to check")
	if strings.Count(before, "waiting for your yes") != strings.Count(after, "waiting for your yes") {
		t.Error("an unclear mark changed what waits")
	}
	_, body := get(t, f.srv, f.visitPage1)
	want(t, "visit page", body, "You said the picture is too poor to tell.", "93% sure", "Clear my mark")
	_, file := get(t, f.srv, "/day.csv?day=2026-12-23")
	want(t, "day file", file, "cannot tell")
}

func TestLabelRefusesAndSkips(t *testing.T) {
	f := newFixture(t)
	form := func(kv ...string) url.Values {
		v := url.Values{"run": {f.r1}, "id": {"v1"}}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	for _, bad := range []url.Values{
		form("verdict", "great"),
		form("verdict", "renamed", "to", "nothing"),
		form("verdict", "renamed", "to", "typed", "typed", "Flying Banana"),
	} {
		if code, _, _ := post(t, f.srv, "/label/mark", bad, nil); code != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if code, _, _ := post(t, f.srv, "/label/mark", form("verdict", "right"), map[string]string{"Origin": "http://elsewhere.example"}); code != http.StatusForbidden {
		t.Errorf("another site's form: %d", code)
	}
	if _, ok, _ := f.st.MarkOf(f.r1, "v1"); ok {
		t.Fatal("a refused answer marked the visit")
	}
	if code, loc, _ := post(t, f.srv, "/label/skip", form(), nil); code != http.StatusSeeOther || loc != "/label" {
		t.Fatalf("skip: %d %q", code, loc)
	}
	_, body := get(t, f.srv, "/label?"+form().Encode())
	if strings.Contains(body, "Right: Northern Cardinal") {
		t.Error("a skipped visit is shown again")
	}
	for _, id := range []string{f.r1, f.r2} {
		post(t, f.srv, "/label/skip", url.Values{"run": {id}, "id": {"v2"}}, nil)
	}
	_, body = get(t, f.srv, "/label")
	want(t, "all skipped", body, "No sighting is left to label.", "Show the 3 skipped again")
	post(t, f.srv, "/label/unskip", url.Values{}, nil)
	_, body = get(t, f.srv, "/label")
	want(t, "after unskip", body, "Can't tell")
}
