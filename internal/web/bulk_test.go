package web

import (
	"image"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"lifercam/internal/core"
	"lifercam/internal/store"
)

func (f *fixture) picks(do string, visits ...string) url.Values {
	v := url.Values{"next": {"/?day=2026-12-23"}}
	if do != "" {
		v.Set("do", do)
	}
	for _, p := range visits {
		v.Add("v", p)
	}
	return v
}

func TestSelectModeTicksVisits(t *testing.T) {
	f := newFixture(t)
	_, body := get(t, f.srv, "/?day=2026-12-23")
	want(t, "day", body, ">Select</a>", `select=1`, "<select name=\"species\"")
	if strings.Contains(body, `name="v"`) {
		t.Error("ticks without Select")
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&select=1")
	want(t, "select", body, `action="/visits/bulk"`, `value="`+f.r1+`|v1"`, "Select all shown", "Not a bird", "It was", "Clear my marks",
		"Keep for good", "Stop keeping", ">Delete</button>", "names.js")
	if strings.Contains(body, " checked") || strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("ticked unasked, or the page reloads under the ticks")
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&select=all")
	if n := strings.Count(body, " checked>"); n != 4 {
		t.Errorf("%d ticked, want 4", n)
	}
}

func TestSelectAllShownIsWhatTheFilterShows(t *testing.T) {
	f := newFixture(t)
	_, body := get(t, f.srv, "/?day=2026-12-23&species=card&select=all")
	if n := strings.Count(body, " checked>"); n != 1 || !strings.Contains(body, "Showing 1 of 4 visits.") {
		t.Errorf("%d ticked", n)
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&species=unknown&select=all")
	if n := strings.Count(body, " checked>"); n != 2 {
		t.Errorf("not named: %d ticked", n)
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&camera=nowhere")
	want(t, "no match", body, "No visit on this day matches.", "Showing 0 of 4")
}

func TestManyVisitsAreMarkedAndUndoneAtOnce(t *testing.T) {
	f := newFixture(t)
	a, b := f.r1+"|v1", f.r1+"|v2"
	if code, _, _ := post(t, f.srv, "/visit/mark", url.Values{"run": {f.r1}, "id": {"v1"}, "verdict": {"renamed"}, "to": {"jay"}}, nil); code != 303 {
		t.Fatal(code)
	}
	code, loc, _ := post(t, f.srv, "/visits/bulk", f.picks("notbird", a, b), nil)
	if code != 303 || !strings.Contains(loc, "undo=") {
		t.Fatalf("%d %q", code, loc)
	}
	_, body := get(t, f.srv, loc)
	want(t, "after", body, "2 visits marked Not a bird.", ">Undo</button>", "Not a bird (2)")
	u, _ := url.Parse(loc)
	code, loc, _ = post(t, f.srv, "/check/undo", url.Values{"id": {u.Query().Get("undo")}, "next": {"/?day=2026-12-23"}}, nil)
	if code != 303 {
		t.Fatal(code)
	}
	_, body = get(t, f.srv, loc)
	want(t, "undone", body, "Undone. 2 visits are back as before.", "Blue Jay")
	m, ok, err := f.st.MarkOf(f.r1, "v1")
	if err != nil || !ok || m.Species != "jay" {
		t.Errorf("the earlier mark: %+v %v %v", m, ok, err)
	}
	if _, ok, _ := f.st.MarkOf(f.r1, "v2"); ok {
		t.Error("a visit with no mark got one")
	}
}

func TestItWasNamesAllOfThem(t *testing.T) {
	f := newFixture(t)
	for _, form := range []url.Values{{"to": {"typed"}, "typed": {"blue jay"}}, {"to": {"jay"}}} {
		for k, v := range f.picks("", f.r1+"|v1", f.r1+"|v2") {
			form[k] = v
		}
		code, loc, _ := post(t, f.srv, "/visits/bulk", form, nil)
		if code != 303 {
			t.Fatal(code)
		}
		if _, body := get(t, f.srv, loc); !strings.Contains(body, "2 visits marked as Blue Jay.") && !strings.Contains(body, "Nothing needed changing.") {
			t.Errorf("no line: %s", loc)
		}
	}
	form := f.picks("", f.r1+"|v1")
	form.Set("to", "typed")
	form.Set("typed", "Dodo")
	if code, _, body := post(t, f.srv, "/visits/bulk", form, nil); code != 400 || !strings.Contains(body, "does not know a bird") {
		t.Errorf("an unknown name: %d", code)
	}
}

func TestBulkActionsAreGuardedAndCapped(t *testing.T) {
	f := newFixture(t)
	form := f.picks("notbird", f.r1+"|v1")
	for _, hdr := range []map[string]string{{"Origin": "http://elsewhere.example"}, {"Origin": "null"}, {"X-None": "1"}} {
		if code, _, _ := post(t, f.srv, "/visits/bulk", form, hdr); code != 403 {
			t.Errorf("%v: %d", hdr, code)
		}
	}
	refused := func(what string, form url.Values, say string) {
		code, _, body := post(t, f.srv, "/visits/bulk", form, nil)
		if code != 400 || !strings.Contains(body, say) {
			t.Errorf("%s: %d, no %q", what, code, say)
		}
	}
	refused("nothing ticked", f.picks("notbird"), "Tick at least one visit first.")
	refused("a bad value", f.picks("notbird", "nonsense"), "not a choice")
	refused("a bad action", f.picks("burn", f.r1+"|v1"), "not a choice")
	refused("a missing visit", f.picks("notbird", f.r1+"|v1", f.r1+"|zz"), "nothing was changed")
	many := f.picks("notbird")
	for i := range store.MaxBulk + 1 {
		many.Add("v", f.r1+"|"+strconv.Itoa(i))
	}
	refused("too many", many, "at most 1000")
	if _, ok, _ := f.st.MarkOf(f.r1, "v1"); ok {
		t.Error("a refused action marked a visit")
	}
	// A thousand long ids fit in one form.
	long := f.picks("notbird")
	for i := range store.MaxBulk {
		long.Add("v", f.r1+"|a-camera-with-a-long-name-20261223T100000.000-avibase-00124D98-"+strconv.Itoa(i))
	}
	refused("a thousand", long, "not there any more")
}

func TestDeletingAsksOnceThenRemovesEverything(t *testing.T) {
	f := newFixture(t)
	pictures := func() int {
		n := 0
		filepath.WalkDir(f.st.MediaDir(), func(_ string, d os.DirEntry, err error) error { //nolint:errcheck
			if err == nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	before := pictures()
	form := f.picks("delete", f.r1+"|v1", f.r1+"|v2")
	code, _, body := post(t, f.srv, "/visits/bulk", form, nil)
	if code != 200 {
		t.Fatal(code)
	}
	want(t, "the question", body, "Delete 2 visits and their pictures? This cannot be undone.", "Yes, delete 2 visits", `value="yes"`)
	if pictures() != before {
		t.Fatal("deleted before the second press")
	}
	form.Set("confirm", "yes")
	code, loc, _ := post(t, f.srv, "/visits/bulk", form, nil)
	if code != 303 {
		t.Fatal(code)
	}
	_, body = get(t, f.srv, loc)
	want(t, "after", body, "2 visits deleted.")
	if pictures() != before-2 {
		t.Errorf("%d pictures of %d", pictures(), before)
	}
	if strings.Contains(body, "Northern Cardinal") || strings.Contains(body, f.r1+"%7Cv1") {
		t.Error("the deleted visit is still listed")
	}
	if code, _ := get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()); code != 404 {
		t.Errorf("its page: %d", code)
	}
	if _, body := get(t, f.srv, "/?run="+f.replay); !strings.Contains(body, "Northern Cardinal") {
		t.Error("the replay lost its visit")
	}
}

func TestAKeptOrOpenVisitCannotBeDeleted(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetKept(f.r1, "v1", true); err != nil {
		t.Fatal(err)
	}
	code, _, body := post(t, f.srv, "/visits/bulk", f.picks("delete", f.r1+"|v1", f.r1+"|v2"), nil)
	if code != 400 || !strings.Contains(body, "kept for good") {
		t.Errorf("kept: %d", code)
	}
	// r2 is the run going on, and its v1 is still open.
	code, _, body = post(t, f.srv, "/visits/bulk", f.picks("delete", f.r2+"|v1"), nil)
	if code != 400 || !strings.Contains(body, "still going on") {
		t.Errorf("open: %d", code)
	}
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode())
	want(t, "kept", body, "stop keeping it first")
	if strings.Contains(body, "Delete this visit") {
		t.Error("a kept visit offers Delete")
	}
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v2"}}.Encode())
	want(t, "plain", body, "Delete this visit")
}

func TestAreasShowOnTheDayTheVisitAndTheFile(t *testing.T) {
	f := newFixture(t)
	crop := image.NewRGBA(image.Rect(0, 0, 8, 8))
	row, _, _, err := f.st.Visit(f.r1, "v1")
	if err != nil {
		t.Fatal(err)
	}
	v := core.Visit{ID: "v1", Camera: "feeder", Species: "card", P: 0.93, Start: row.Start, End: row.End, Count: 2, Tracks: []int64{1},
		Best: core.Shot{Time: row.Start, Crop: crop}, Area: `<script>x</script>`}
	if err := f.st.SaveVisit(f.r1, v, true); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, f.srv, "/?day=2026-12-23")
	want(t, "day", body, " · &lt;script&gt;x&lt;/script&gt;", "Every area")
	if strings.Contains(body, "<script>x") {
		t.Error("a name with markup is not escaped")
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&area="+url.QueryEscape("in:<script>x</script>")+"&select=all")
	if n := strings.Count(body, " checked>"); n != 1 {
		t.Errorf("the area filter shows %d", n)
	}
	_, body = get(t, f.srv, "/?day=2026-12-23&area=none&select=all")
	if n := strings.Count(body, " checked>"); n != 3 {
		t.Errorf("no named area shows %d", n)
	}
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode())
	want(t, "visit", body, "At the &lt;script&gt;x&lt;/script&gt;")
	_, body = get(t, f.srv, "/day.csv?day=2026-12-23")
	want(t, "file", body, "marked,kept,area", ",<script>x</script>\n")
}

// areaSetup is a Setup that only holds one camera's areas.
type areaSetup struct {
	emptySetup
	list []core.Area
	err  error
}

func (a *areaSetup) HasCamera() bool { return true }
func (a *areaSetup) Form(name, _ string) (CameraForm, error) {
	return CameraForm{Original: name, Name: name, Brand: "other"}, nil
}
func (a *areaSetup) CameraAreas(string) []core.Area     { return a.list }
func (a *areaSetup) CameraWindows(string) []core.Window { return nil }
func (a *areaSetup) SetAreas(_ string, list []core.Area) error {
	if a.err == nil {
		a.list = list
	}
	return a.err
}

func TestTheCameraPageSavesAreas(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setup := &areaSetup{list: []core.Area{{Name: `"><img src=x>`, X0: 0, Y0: 0, X1: 1, Y1: 1}}}
	srv := httptest.NewServer((&Server{Store: st, Setup: setup}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings/camera?name=feeder")
	want(t, "page", body, "Areas on the picture", "needs JavaScript", "/settings/areas.js")
	if strings.Contains(body, "<img src=x>") {
		t.Error("a name with markup is not escaped")
	}
	if code, js := get(t, srv, "/settings/areas.js"); code != 200 || !strings.Contains(js, "pointerdown") {
		t.Error("no script")
	}
	form := url.Values{"name": {"feeder"}, "areas": {`[{"name":"Bath","x0":0.1,"y0":0.1,"x1":0.5,"y1":0.5}]`}}
	code, loc, _ := post(t, srv, "/settings/camera/areas", form, nil)
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=areas") || len(setup.list) != 1 || setup.list[0].Name != "Bath" {
		t.Errorf("save: %d %q %+v", code, loc, setup.list)
	}
	if code, _, _ := post(t, srv, "/settings/camera/areas", form, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 {
		t.Errorf("cross-site: %d", code)
	}
	form.Set("areas", "nonsense")
	if code, _, _ := post(t, srv, "/settings/camera/areas", form, nil); code != 400 {
		t.Errorf("nonsense: %d", code)
	}
}
