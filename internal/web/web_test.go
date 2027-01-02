package web

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/store"
)

type fakeNames map[string]string

func (f fakeNames) Common(id string) string     { return f[id] }
func (f fakeNames) Scientific(id string) string { return "Sci " + f[id] }

// fakeBook is a Names that also lets the owner type a name.
type fakeBook struct{ fakeNames }

func (b fakeBook) Lookup(name string) (string, bool) {
	for id, n := range b.fakeNames {
		if strings.EqualFold(n, strings.TrimSpace(name)) {
			return id, true
		}
	}
	return "", false
}

func (b fakeBook) CommonNames() []string {
	var out []string
	for _, n := range b.fakeNames {
		out = append(out, n)
	}
	return out
}

var names = fakeBook{fakeNames{"card": "Northern Cardinal", "wren": "Carolina Wren", "rare": "Painted Bunting", "jay": "Blue Jay"}}

func get(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

var noFollow = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// post sends a form as the page's own form would: with an Origin of this server.
func post(t *testing.T, srv *httptest.Server, path string, form url.Values, hdr map[string]string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if hdr == nil {
		hdr = map[string]string{"Origin": srv.URL}
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), string(body)
}

type fixture struct {
	st         *store.Store
	srv        *httptest.Server
	r1, r2     string
	replay     string
	loc        *time.Location
	visitPage1 string
}

// newFixture makes one day across two live runs (the program restarted) and a
// bench replay. Run 1: a cardinal and an unknown bird. Run 2: a wren that is
// still here, and a sighting whose first guess (Painted Bunting) was never
// recorded in the state.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	loc := time.UTC
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, loc)
	f := &fixture{st: st, loc: loc}
	f.r1 = store.NewRunID(t0, "live")
	f.r2 = store.NewRunID(t0.Add(4*time.Hour), "live")
	f.replay = store.NewRunID(t0.Add(5*time.Hour), "replay")
	for _, r := range []store.Run{
		{ID: f.r1, Started: t0, Mode: "live", Source: "feeder"},
		{ID: f.r2, Started: t0.Add(4 * time.Hour), Mode: "live", Source: "feeder"},
		{ID: f.replay, Started: t0.Add(5 * time.Hour), Mode: "replay", Source: "clip.mkv"},
	} {
		if err := st.BeginRun(r); err != nil {
			t.Fatal(err)
		}
	}
	crop := image.NewRGBA(image.Rect(0, 0, 16, 16))
	add := func(run string, id int64, vid string, at time.Time, species string, p float64, cands []core.Candidate, note string, closed bool, count int) {
		tr := core.Track{ID: id, Camera: "feeder", Start: at, End: at.Add(9 * time.Second), Hits: 20, MaxScore: 0.9,
			Species: species, P: p, Candidates: cands,
			Shots: []core.Shot{{Time: at.Add(time.Second), Box: core.Box{0, 0, 50, 80}, FrameW: 100, FrameH: 100, Score: 0.9, Quality: 1, Crop: crop}}}
		if err := st.SaveTrack(run, tr, note); err != nil {
			t.Fatal(err)
		}
		v := core.Visit{ID: vid, Camera: "feeder", Species: species, P: p, Start: tr.Start, End: tr.End, Count: count, Tracks: []int64{id}, Best: tr.Shots[0]}
		if err := st.SaveVisit(run, v, closed); err != nil {
			t.Fatal(err)
		}
	}
	add(f.r1, 1, "v1", t0, "card", 0.93, []core.Candidate{{ID: "card", P: 0.93}, {ID: "wren", P: 0.04}}, "", true, 2)
	add(f.r1, 2, "v2", t0.Add(time.Minute), "", 0, []core.Candidate{{ID: "card", P: 0.4}}, "", true, 1)
	add(f.r2, 1, "v1", t0.Add(4*time.Hour), "wren", 0.8, []core.Candidate{{ID: "wren", P: 0.8}, {ID: "jay", P: 0.1}}, "", false, 1)
	add(f.r2, 2, "v2", t0.Add(4*time.Hour+time.Minute), "", 0, []core.Candidate{{ID: "rare", P: 0.6}, {ID: "jay", P: 0.2}}, "never recorded in US-OK", true, 1)
	add(f.replay, 1, "v1", t0.Add(5*time.Hour), "card", 0.9, []core.Candidate{{ID: "card", P: 0.9}}, "", true, 1)
	// a sighting that is in no visit
	if err := st.SaveTrack(f.r1, core.Track{ID: 9, Camera: "feeder", Start: t0.Add(2 * time.Hour), End: t0.Add(2*time.Hour + time.Second), Hits: 2, MaxScore: 0.3,
		Candidates: []core.Candidate{{ID: "card", P: 0.4}}}, "ignored"); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, Names: names, ActiveRun: f.r2, CouldBeMin: 0.25, NameMin: 0.50, Loc: loc,
		Status: func() any { return []map[string]string{{"camera": "feeder", "line": "5.0 frames a second"}} }}
	f.srv = httptest.NewServer(s.Handler())
	t.Cleanup(f.srv.Close)
	f.visitPage1 = "/visit?" + url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	return f
}

func (f *fixture) eff(t *testing.T, run, id string) store.EffVisit {
	t.Helper()
	e, ok, err := f.st.EffVisitByID(run, id)
	if err != nil || !ok {
		t.Fatalf("visit %s %s: %v %v", run, id, ok, err)
	}
	return e
}

func want(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s lacks %q", what, w)
		}
	}
	if strings.Contains(body, "could not be finished") {
		t.Errorf("%s was cut short:\n%s", what, body)
	}
}

func TestPages(t *testing.T) {
	f := newFixture(t)
	code, body := get(t, f.srv, "/")
	if code != 200 {
		t.Fatalf("day page: status %d\n%s", code, body)
	}
	// The day spans both live runs; named visits wait; nothing counts yet.
	want(t, "day page", body, "Wed 23 Dec 2026", "Northern Cardinal", "Carolina Wren", "Unknown bird", "2 at once",
		"waiting for your yes", "here now", "Here now", "5.0 frames a second", "3 to check", "1 not counted",
		`<span class="num">0</span><span class="lbl">Seen</span>`, "2 not named", "93% sure")
	// Species not yet answered at the feeder are shown, each marked as waiting.
	if tiles := card(t, body, "Species today"); strings.Count(tiles, "<article class=\"tile") != strings.Count(tiles, "<article class=\"tile waiting") ||
		!strings.Contains(tiles, `<span class="flag wait">Waiting for your yes</span>`) {
		t.Errorf("a species with no answer counts today:\n%s", tiles)
	}
	if strings.Contains(body, `run=`+f.replay) && strings.Contains(body, "clip.mkv") {
		t.Error("a replay leaked into the day")
	}

	// A visit page carries run + id.
	code, body = get(t, f.srv, f.visitPage1)
	if code != 200 {
		t.Fatalf("visit page %d", code)
	}
	want(t, "visit page", body, "Northern Cardinal", "Is the name right?", "Right", "Wrong", "Not a bird", "Carolina Wren 4%", "/media/", "93% sure")
	if strings.Contains(body, "Clear my mark") {
		t.Error("an unmarked visit offers to clear a mark")
	}
	// The same id in the other run is another visit.
	code, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r2}, "id": {"v1"}}.Encode())
	want(t, "second run's visit", body, "Carolina Wren")
	if code != 200 {
		t.Errorf("status %d", code)
	}
	if code, _ = get(t, f.srv, "/visit?run="+f.r1+"&id=nope"); code != 404 {
		t.Errorf("a missing visit gave status %d, want 404", code)
	}
	code, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r2}, "id": {"v2"}}.Encode())
	want(t, "waiting visit page", body, "never recorded in US-OK", "Painted Bunting 60%")
	if code != 200 {
		t.Errorf("status %d", code)
	}

	code, body = get(t, f.srv, "/check")
	if code != 200 {
		t.Fatalf("check %d", code)
	}
	want(t, "check page", body, "New to this feeder", "Northern Cardinal?", "Carolina Wren?", "Painted Bunting?", "Not named: never recorded in US-OK",
		"Yes, it comes here", "No, it was", "Never name Painted Bunting here", "3 species waiting", `<script src="/names.js?v=`)

	code, body = get(t, f.srv, "/list")
	want(t, "list page", body, "No species has counted yet")
	if code != 200 {
		t.Errorf("list %d", code)
	}
	code, body = get(t, f.srv, "/loose")
	want(t, "loose page", body, "Sighting 9")
	if code != 200 {
		t.Errorf("loose %d", code)
	}
	code, body = get(t, f.srv, "/runs")
	want(t, "runs page", body, f.r1, f.replay, "running now")
	if code != 200 {
		t.Errorf("runs %d", code)
	}
	code, body = get(t, f.srv, "/status.json")
	if code != 200 || !strings.Contains(body, `"run":"`+f.r2+`"`) {
		t.Errorf("status: %d %s", code, body)
	}
	// One run by itself, as before: the replay shows its own visit only.
	code, body = get(t, f.srv, "/?run="+f.replay)
	want(t, "replay view", body, "Run "+f.replay, "Northern Cardinal")
	if code != 200 || strings.Contains(body, "Carolina Wren") {
		t.Errorf("replay view %d or it holds a live visit", code)
	}
	if code, _ = get(t, f.srv, "/?run=nope"); code != 404 {
		t.Errorf("an unknown run gave %d", code)
	}
	// Another day is empty, not an error.
	code, body = get(t, f.srv, "/?day=2026-12-01")
	if code != 200 || !strings.Contains(body, "Nothing seen or heard on this day.") || strings.Contains(body, "Here now") {
		t.Errorf("empty day: status %d", code)
	}
	// A picture the day page links to is served.
	_, day := get(t, f.srv, "/")
	start := strings.Index(day, `src="/media/`)
	if start < 0 {
		t.Fatal("the day page shows no picture")
	}
	pic := day[start+5:]
	pic = pic[:strings.Index(pic, `"`)]
	if code, _ = get(t, f.srv, pic); code != 200 {
		t.Errorf("picture %s gave status %d", pic, code)
	}
}

func TestVisitActions(t *testing.T) {
	f := newFixture(t)
	form := func(kv ...string) url.Values {
		v := url.Values{"run": {f.r1}, "id": {"v1"}, "next": {f.visitPage1}}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	// Right: redirect back, mark kept, species answered yes, now counted.
	code, loc, _ := post(t, f.srv, "/visit/mark", form("verdict", "right"), nil)
	if code != http.StatusSeeOther || loc != f.visitPage1 {
		t.Fatalf("right: %d %q", code, loc)
	}
	if e := f.eff(t, f.r1, "v1"); !e.Counted || e.Mark == nil || e.Mark.Verdict != "right" {
		t.Fatalf("after right: %+v", e)
	}
	_, day := get(t, f.srv, "/")
	want(t, "day after right", day, "Species today", `<span class="pill seen">seen &times; 1</span>`, "you said right")
	_, body := get(t, f.srv, f.visitPage1)
	want(t, "visit after right", body, "You said the name is right.", "Clear my mark")
	_, list := get(t, f.srv, "/list")
	want(t, "list after right", list, "Northern Cardinal", `<span class="pill seen">seen &times; 1</span>`, "Last seen ")

	// Wrong, one of the guesses.
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "wren"), nil); code != http.StatusSeeOther {
		t.Fatalf("renamed to a guess: %d", code)
	}
	if e := f.eff(t, f.r1, "v1"); e.Species != "wren" || !e.Counted {
		t.Fatalf("renamed: %+v", e)
	}
	// Wrong, a typed name (any case).
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "typed", "typed", "  blue JAY "), nil); code != http.StatusSeeOther {
		t.Fatalf("typed: %d", code)
	}
	if e := f.eff(t, f.r1, "v1"); e.Species != "jay" {
		t.Fatalf("typed: %+v", e)
	}
	// An unknown typed name is refused, plainly, and nothing changes.
	code, _, body = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "typed", "typed", "Flying Banana"), nil)
	if code != http.StatusBadRequest || !strings.Contains(body, "does not know a bird called") || !strings.Contains(body, "Flying Banana") {
		t.Fatalf("unknown typed name: %d\n%s", code, body)
	}
	if e := f.eff(t, f.r1, "v1"); e.Species != "jay" {
		t.Fatalf("a refused name changed the visit: %+v", e)
	}
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "typed", "typed", ""), nil); code != http.StatusBadRequest {
		t.Errorf("an empty typed name: %d", code)
	}
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "not-a-species"), nil); code != http.StatusBadRequest {
		t.Errorf("an invented id: %d", code)
	}
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "great"), nil); code != http.StatusBadRequest {
		t.Errorf("an invented verdict: %d", code)
	}
	if code, _, _ = post(t, f.srv, "/visit/mark", url.Values{"run": {f.r1}, "id": {"nope"}, "verdict": {"right"}}, nil); code != http.StatusNotFound {
		t.Errorf("a missing visit: %d", code)
	}
	// I don't know.
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "renamed", "to", "unknown"), nil); code != http.StatusSeeOther {
		t.Fatalf("unknown: %d", code)
	}
	if e := f.eff(t, f.r1, "v1"); e.Species != "" || e.Mark == nil || e.Counted {
		t.Fatalf("I don't know: %+v", e)
	}
	// Not a bird: out of the list, still reachable in its own section.
	if code, _, _ = post(t, f.srv, "/visit/mark", form("verdict", "notbird"), nil); code != http.StatusSeeOther {
		t.Fatalf("notbird: %d", code)
	}
	_, day = get(t, f.srv, "/")
	want(t, "day with a not-a-bird visit", day, "Not a bird (1)", "you said not a bird")
	if strings.Count(day, "2 at once") != 0 {
		t.Error("a not-a-bird visit is still in the visit list")
	}
	// Clear my mark.
	if code, loc, _ = post(t, f.srv, "/visit/clear", form(), nil); code != http.StatusSeeOther || loc != f.visitPage1 {
		t.Fatalf("clear: %d %q", code, loc)
	}
	if e := f.eff(t, f.r1, "v1"); e.Mark != nil || e.Species != "card" {
		t.Fatalf("cleared: %+v", e)
	}
	// A redirect target off this site is not followed.
	if _, loc, _ = post(t, f.srv, "/visit/clear", form("next", "https://evil.example/x"), nil); loc != "/" {
		t.Errorf("an outside next gave %q", loc)
	}
	if _, loc, _ = post(t, f.srv, "/visit/clear", form("next", "//evil.example/x"), nil); loc != "/" {
		t.Errorf("a protocol-relative next gave %q", loc)
	}
}

func TestCheckActions(t *testing.T) {
	f := newFixture(t)
	next := url.Values{"next": {"/check"}}
	with := func(kv ...string) url.Values {
		v := url.Values{"next": {"/check"}}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	_ = next

	// Yes, a named species comes here: it counts everywhere, on every day.
	if code, loc, _ := post(t, f.srv, "/check/yes", with("species", "card", "kind", "new"), nil); code != http.StatusSeeOther || loc != "/check?undo=1" {
		t.Fatalf("yes: %d %q", code, loc)
	}
	if e := f.eff(t, f.r1, "v1"); !e.Counted || e.Mark != nil {
		t.Fatalf("after yes: %+v", e)
	}
	// Yes to a sighting never recorded in the state renames its visits.
	if code, _, _ := post(t, f.srv, "/check/yes", with("species", "rare", "kind", "doubtful"), nil); code != http.StatusSeeOther {
		t.Fatalf("yes doubtful: %d", code)
	}
	if e := f.eff(t, f.r2, "v2"); e.Species != "rare" || !e.Counted {
		t.Fatalf("after yes to the doubtful: %+v", e)
	}
	// No, it was something else, and never name the wren here.
	if code, _, _ := post(t, f.srv, "/check/no", with("species", "wren", "kind", "new", "to", "jay", "never", "1"), nil); code != http.StatusSeeOther {
		t.Fatalf("no: %d", code)
	}
	if e := f.eff(t, f.r2, "v1"); e.Species != "jay" || !e.Counted {
		t.Fatalf("after no: %+v", e)
	}
	fe, _ := f.st.Feeder()
	if fe["wren"].Answer != "never" || fe["jay"].Answer != "yes" {
		t.Fatalf("feeder: %+v", fe)
	}
	_, body := get(t, f.srv, "/list")
	want(t, "list", body, "Northern Cardinal", "Painted Bunting", "Blue Jay", "Ruled out", "Carolina Wren", "Undo")
	// Find box.
	_, body = get(t, f.srv, "/list?q=bunt")
	if !strings.Contains(body, `data-find="painted bunting sci painted bunting">`) || !strings.Contains(body, `data-find="blue jay sci blue jay" hidden>`) {
		t.Errorf("find box did not filter:\n%s", body)
	}
	// Undo of a ruled-out species.
	if code, loc, _ := post(t, f.srv, "/list/undo", url.Values{"species": {"wren"}, "next": {"/list"}}, nil); code != http.StatusSeeOther || loc != "/list" {
		t.Fatalf("undo: %d %q", code, loc)
	}
	if fe, _ = f.st.Feeder(); fe["wren"].Answer != "" {
		t.Fatalf("undo left %+v", fe)
	}
	// The unknown-name rule applies to the Check page too, and changes nothing.
	f2 := newFixture(t)
	code, _, rb := post(t, f2.srv, "/check/no", with("species", "card", "kind", "new", "to", "typed", "typed", "Flying Banana"), nil)
	if code != http.StatusBadRequest || !strings.Contains(rb, "does not know a bird called") {
		t.Fatalf("unknown name on check: %d", code)
	}
	if e := f2.eff(t, f2.r1, "v1"); e.Mark != nil {
		t.Errorf("refused, yet marked: %+v", e)
	}
	// "No" with the program's own name is refused.
	if code, _, _ = post(t, f2.srv, "/check/no", with("species", "card", "kind", "new", "to", "card"), nil); code != http.StatusBadRequest {
		t.Errorf("no, it was the same name: %d", code)
	}
	// No, I don't know: marks the doubtful visits unknown; they stop waiting.
	if code, _, _ = post(t, f2.srv, "/check/no", with("species", "rare", "kind", "doubtful", "to", "unknown"), nil); code != http.StatusSeeOther {
		t.Fatalf("no/unknown: %d", code)
	}
	if e := f2.eff(t, f2.r2, "v2"); e.Species != "" || e.Mark == nil {
		t.Fatalf("doubtful marked unknown: %+v", e)
	}
	_, body = get(t, f2.srv, "/check")
	if strings.Contains(body, "Painted Bunting?") {
		t.Error("an answered doubtful card is still there")
	}
	// A bad kind or species is refused.
	if code, _, _ = post(t, f2.srv, "/check/yes", with("species", "card", "kind", "weird"), nil); code != http.StatusBadRequest {
		t.Errorf("bad kind: %d", code)
	}
	if code, _, _ = post(t, f2.srv, "/check/yes", with("species", "x'; DROP TABLE feeder;--", "kind", "new"), nil); code != http.StatusBadRequest {
		t.Errorf("bad species: %d", code)
	}
}

func TestCrossSitePostIsRefused(t *testing.T) {
	f := newFixture(t)
	form := url.Values{"run": {f.r1}, "id": {"v1"}, "verdict": {"notbird"}, "next": {"/"}}
	for name, hdr := range map[string]map[string]string{
		"another site's Origin":    {"Origin": "http://evil.example"},
		"another port":             {"Origin": "http://" + strings.Replace(f.srv.Listener.Addr().String(), ":", "9:", 1)},
		"the null Origin":          {"Origin": "null"},
		"another site's Referer":   {"Referer": "http://evil.example/page"},
		"no Origin and no Referer": {"X-Other": "1"},
	} {
		if code, _, _ := post(t, f.srv, "/visit/mark", form, hdr); code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, code)
		}
	}
	for _, path := range []string{"/check/yes", "/check/no", "/check/undo", "/list/undo", "/visit/clear"} {
		if code, _, _ := post(t, f.srv, path, url.Values{"species": {"card"}, "kind": {"new"}}, map[string]string{"Origin": "http://evil.example"}); code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", path, code)
		}
	}
	if e := f.eff(t, f.r1, "v1"); e.Mark != nil {
		t.Fatalf("a cross-site post changed data: %+v", e)
	}
	// Same host passes, by Origin or (without one) by Referer.
	if code, _, _ := post(t, f.srv, "/visit/mark", form, map[string]string{"Referer": f.srv.URL + "/visit"}); code != http.StatusSeeOther {
		t.Errorf("same-host Referer: %d", code)
	}
	// Writes are POST only.
	for _, path := range []string{"/visit/mark", "/visit/clear", "/check/yes", "/check/no", "/check/undo", "/list/undo"} {
		if code, _ := get(t, f.srv, path); code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: status %d, want 405", path, code)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"": "/", "/": "/", "/check": "/check", "/visit?run=a&id=b": "/visit?run=a&id=b",
		"//evil.example": "/", "https://evil.example": "/", "/\\evil.example": "/", "/a\r\nSet-Cookie: x": "/", "check": "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEmptyStore(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&Server{Store: st}).Handler())
	defer srv.Close()
	code, body := get(t, srv, "/")
	if code != 200 || !strings.Contains(body, "Nothing has been recorded yet") {
		t.Errorf("empty store: status %d\n%s", code, body)
	}
	for _, p := range []string{"/check", "/list", "/loose", "/runs"} {
		if code, _ := get(t, srv, p); code != 200 {
			t.Errorf("%s on an empty store: %d", p, code)
		}
	}
}
