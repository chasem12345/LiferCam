package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/store"
)

// windowSetup is a Setup that only holds one camera's windows.
type windowSetup struct {
	areaSetup
	wins  []core.Window
	saves int
	no    error
}

func (s *windowSetup) CameraWindows(string) []core.Window { return s.wins }
func (s *windowSetup) SetWindows(_ string, list []core.Window) error {
	if s.no != nil {
		return s.no
	}
	list, err := config.CheckWindows(list)
	if err != nil {
		return err
	}
	s.saves++
	s.wins = list
	return nil
}

func (s *windowSetup) is(list ...core.Window) bool { return slices.Equal(s.wins, list) }

func TestTheCameraPageSavesWhereToLook(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setup := &windowSetup{}
	srv := httptest.NewServer((&Server{Store: st, Setup: setup}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings/camera?name=feeder")
	want(t, "page", body, "<h2>Where to look</h2>",
		"LiferCam looks for birds only inside the boxes. A smaller box makes small birds easier to find, because the finder sees them larger. Birds outside every box are not seen.",
		"Look at the whole picture", "/settings/window.js",
		// Without scripts: four numbers, the whole picture to start with.
		`name="left" value="0"`, `name="top" value="0"`, `name="right" value="100"`, `name="bottom" value="100"`)
	if code, js := get(t, srv, "/settings/window.js"); code != 200 || !strings.Contains(js, "pointerdown") {
		t.Error("no script")
	}

	form := url.Values{"name": {"feeder"}, "left": {"20"}, "top": {"25"}, "right": {"80"}, "bottom": {"85"}}
	code, loc, _ := post(t, srv, "/settings/camera/window", form, nil)
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=window") || !setup.is(core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}) {
		t.Fatalf("save: %d %q %+v", code, loc, setup.wins)
	}
	_, body = get(t, srv, "/settings/camera?name=feeder&done=window")
	want(t, "saved", body, "Saved. LiferCam looks for birds inside the box.",
		`name="left" value="20"`, `name="top" value="25"`, `name="right" value="80"`, `name="bottom" value="85"`)

	// The tick box: cut the box from the large stream.
	if strings.Contains(body, `name="fromlarge" value="1" checked`) || !strings.Contains(body, "Cut the boxes from the large stream") {
		t.Error("the large-stream tick box is wrong before it is ticked")
	}
	form.Set("fromlarge", "1")
	if code, _, _ := post(t, srv, "/settings/camera/window", form, nil); code != http.StatusSeeOther || !anyFromLarge(setup.wins) {
		t.Fatalf("the tick was not saved: %d %+v", code, setup.wins)
	}
	if _, body = get(t, srv, "/settings/camera?name=feeder"); !strings.Contains(body, `name="fromlarge" value="1" checked`) {
		t.Error("the tick is not shown")
	}
	form.Del("fromlarge")
	if code, _, _ := post(t, srv, "/settings/camera/window", form, nil); code != http.StatusSeeOther || anyFromLarge(setup.wins) {
		t.Fatalf("the tick was not taken away: %d %+v", code, setup.wins)
	}
	setup.saves = 1

	if code, _, _ := post(t, srv, "/settings/camera/window", form, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 {
		t.Errorf("cross-site: %d", code)
	}
	for name, bad := range map[string]url.Values{
		"not a number": {"name": {"feeder"}, "left": {"x"}, "top": {"0"}, "right": {"100"}, "bottom": {"100"}},
		"a side gone":  {"name": {"feeder"}, "left": {"0"}, "top": {"0"}, "right": {"100"}},
		"all zero":     {"name": {"feeder"}, "left": {"0"}, "top": {"0"}, "right": {"0"}, "bottom": {"0"}},
	} {
		if code, _, _ := post(t, srv, "/settings/camera/window", bad, nil); code != 400 || setup.saves != 1 {
			t.Errorf("%s: %d, %d saves", name, code, setup.saves)
		}
	}
	setup.no = errors.New("The box is too small.")
	if code, _, page := post(t, srv, "/settings/camera/window", form, nil); code != 400 || !strings.Contains(page, "The box is too small.") {
		t.Errorf("a refusal: %d", code)
	}
	setup.no = nil

	// The button for the whole picture, whatever the fields hold.
	form.Set("whole", "1")
	form.Set("left", "nonsense")
	code, loc, _ = post(t, srv, "/settings/camera/window", form, nil)
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=wholepicture") || len(setup.wins) != 0 {
		t.Fatalf("reset: %d %q %+v", code, loc, setup.wins)
	}
}

// boxForm is the form with one row for each box, each side in percent.
func boxForm(boxes ...[4]string) url.Values {
	form := url.Values{"name": {"feeder"}}
	for _, b := range boxes {
		for i, name := range []string{"left", "top", "right", "bottom"} {
			form.Add(name, b[i])
		}
	}
	return form
}

func TestTheCameraPageSavesSeveralBoxes(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setup := &windowSetup{}
	srv := httptest.NewServer((&Server{Store: st, Setup: setup}).Handler())
	defer srv.Close()
	a, b := [4]string{"0", "0", "50", "50"}, [4]string{"50", "0", "100", "50"}
	c, d := [4]string{"0", "50", "50", "100"}, [4]string{"50", "50", "100", "100"}
	first, second := core.Window{X1: 0.5, Y1: 0.5}, core.Window{X0: 0.5, X1: 1, Y1: 0.5}

	for n, boxes := range map[int][][4]string{1: {a}, 2: {a, b}, 4: {a, b, c, d}} {
		code, loc, _ := post(t, srv, "/settings/camera/window", boxForm(boxes...), nil)
		if code != http.StatusSeeOther || !strings.Contains(loc, "done=window") || len(setup.wins) != n {
			t.Fatalf("%d boxes: %d %q %+v", n, code, loc, setup.wins)
		}
		_, body := get(t, srv, "/settings/camera?name=feeder&done=window")
		if got := strings.Count(body, `class="wdel"`); got != n+1 { // and the one the script copies
			t.Errorf("%d boxes: %d rows", n, got-1)
		}
		if spare := strings.Contains(body, "For one more box"); spare != (n < 4) {
			t.Errorf("%d boxes: a row for one more %t", n, spare)
		}
		want(t, "page", body, "bird seen in two boxes is counted once", "Add a box", "A camera can have at most 4 boxes.")
		if strings.Contains(body, "replaces them") {
			t.Error("the old warning is still there")
		}
	}

	// An empty row is no box, and the large stream is for all of them.
	form := boxForm(a, [4]string{}, b)
	form.Set("fromlarge", "1")
	large1, large2 := first, second
	large1.FromLarge, large2.FromLarge = true, true
	if code, _, _ := post(t, srv, "/settings/camera/window", form, nil); code != http.StatusSeeOther || !setup.is(large1, large2) {
		t.Fatalf("an empty row: %d %+v", code, setup.wins)
	}

	setup.wins, setup.saves = []core.Window{first, second}, 0
	for name, bad := range map[string]url.Values{
		"five":       boxForm(a, b, c, d, a),
		"outside":    boxForm(a, [4]string{"50", "0", "101", "50"}),
		"below zero": boxForm(a, [4]string{"-1", "0", "50", "50"}),
		"inside out": boxForm(a, [4]string{"60", "0", "10", "50"}),
		"too small":  boxForm(a, [4]string{"0", "0", "10", "50"}),
		"not a num":  boxForm(a, [4]string{"NaN", "0", "50", "50"}),
		"infinite":   boxForm(a, [4]string{"0", "0", "Inf", "50"}),
		"half a row": boxForm(a, [4]string{"0", "0", "", ""}),
		"uneven":     {"name": {"feeder"}, "left": {"0", "1"}, "top": {"0"}, "right": {"50"}, "bottom": {"50"}},
		"nothing":    {"name": {"feeder"}},
	} {
		code, _, page := post(t, srv, "/settings/camera/window", bad, nil)
		if code != http.StatusBadRequest || setup.saves != 0 || !setup.is(first, second) {
			t.Errorf("%s: %d, %d saves %s", name, code, setup.saves, page)
		}
	}

	// The last box deleted on the page.
	code, loc, _ := post(t, srv, "/settings/camera/window", url.Values{"name": {"feeder"}, "none": {"1"}}, nil)
	if code != http.StatusSeeOther || !strings.Contains(loc, "done=wholepicture") || len(setup.wins) != 0 {
		t.Fatalf("no box: %d %q %+v", code, loc, setup.wins)
	}
}

func TestStatusNamesACamerasBoxes(t *testing.T) {
	box := core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}
	got := statusCameras([]CameraCard{{Name: "feeder", Windows: []core.Window{box, box}}, {Name: "yard"}})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	one := `{"x0":0.2,"y0":0.25,"x1":0.8,"y1":0.85}`
	if n := strings.Count(string(raw), `"windows"`); n != 1 || !strings.Contains(string(raw), `"windows":[`+one+`,`+one+`]`) {
		t.Errorf("%s", raw)
	}
}
