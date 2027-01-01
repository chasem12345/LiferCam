package setup

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

func TestSavingAWindowGivesTheCameraItsNewSettings(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	applies := r.box.applies
	win := core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}
	only := func() []core.Window { return r.s.CameraWindows("Feeder") }
	if err := r.s.SetWindows("Feeder", []core.Window{win}); err != nil {
		t.Fatal(err)
	}
	if r.box.applies != applies+1 || r.s.Cameras()[0].Window != win {
		t.Errorf("the cameras were not given the window: %d applies", r.box.applies-applies)
	}
	if !slices.Equal(only(), []core.Window{win}) || r.saved(t).Cameras[0].Window != win {
		t.Error("not saved")
	}
	if err := r.s.SetWindows("Feeder", []core.Window{{X1: 0.1, Y1: 1}}); err == nil || !slices.Equal(only(), []core.Window{win}) {
		t.Error("a bad window was taken")
	}
	if err := r.s.SetWindows("gone", []core.Window{win}); err == nil {
		t.Error("a window for no camera")
	}
	// Changing the camera on its page keeps the window.
	f, err := r.s.Form("Feeder", "")
	if err != nil {
		t.Fatal(err)
	}
	f, err = r.s.Form("", r.s.Test(t.Context(), resubmit(f)))
	if err != nil {
		t.Fatal(err)
	}
	if token, ok := r.s.Save(resubmit(f)); !ok {
		bad, _ := r.s.Form("", token)
		t.Fatalf("not saved: %s", bad.Problem)
	}
	if r.saved(t).Cameras[0].Window != win {
		t.Error("saving the camera lost its window")
	}
	if err := r.s.SetWindows("Feeder", []core.Window{{X1: 1, Y1: 1}}); err != nil || len(only()) != 0 {
		t.Error("the window cannot be taken away")
	}
}

func TestSavingNoneOneTwoAndFourWindows(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	all := []core.Window{
		{X1: 0.5, Y1: 0.5}, {X0: 0.5, X1: 1, Y1: 0.5},
		{Y0: 0.5, X1: 0.5, Y1: 1}, {X0: 0.5, Y0: 0.5, X1: 1, Y1: 1},
	}
	for _, n := range []int{4, 2, 1, 0} {
		if err := r.s.SetWindows("Feeder", all[:n]); err != nil {
			t.Fatalf("%d boxes: %v", n, err)
		}
		cam := r.saved(t).Cameras[0]
		if !slices.Equal(cam.Boxes(), all[:n]) || (cam.Windows != "") != (n > 1) || (cam.Window != core.Window{}) != (n == 1) {
			t.Errorf("%d boxes saved as %+v and %q", n, cam.Window, cam.Windows)
		}
		if o := r.s.Overview(); len(o.Cameras[0].Windows) != n {
			t.Errorf("status is not told of %d boxes: %+v", n, o.Cameras[0].Windows)
		}
	}
	for name, bad := range map[string][]core.Window{
		"five":              append(slices.Clone(all), all[0]),
		"outside":           {all[0], {X0: 0.5, X1: 1.2, Y1: 1}},
		"inside out":        {all[0], {X0: 0.8, X1: 0.2, Y1: 1}},
		"too small":         {all[0], {X1: 0.2, Y1: 1}},
		"the whole and one": {all[0], {X1: 1, Y1: 1}},
	} {
		if err := r.s.SetWindows("Feeder", bad); err == nil || len(r.s.CameraWindows("Feeder")) != 0 {
			t.Errorf("%s was taken: %v", name, err)
		}
	}
}

// The page itself, sent back as it was shown, leaves a file with several boxes
// as it was: sides finer than the page writes them and each box's own mark too.
func TestSavingThePageUntouchedKeepsTheFile(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	boxes := []core.Window{
		{X0: 0.123456, Y0: 0.2, X1: 0.523456, Y1: 0.8},
		{X0: 0.4, Y0: 1.0 / 3, X1: 0.9, Y1: 0.9, FromLarge: true},
	}
	c, err := r.s.change(func(c *config.Config) error { return c.Cameras[0].SetBoxes(boxes) })
	if err != nil {
		t.Fatal(err)
	}
	r.s.use(c)
	before, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	defer srv.Close()

	res, err := http.Get(srv.URL + "/settings/camera?name=Feeder")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	page := string(raw)
	_, page, _ = strings.Cut(page, `id="windowform"`)
	page, _, _ = strings.Cut(page, `</form>`)
	// What a browser with scripts does not send.
	page = regexp.MustCompile(`(?s)<(noscript|template).*?</(noscript|template)>`).ReplaceAllString(page, "")
	form := url.Values{}
	for _, m := range regexp.MustCompile(`<input ([^>]*)>`).FindAllStringSubmatch(page, -1) {
		a := map[string]string{}
		for _, p := range regexp.MustCompile(`(\w+)="([^"]*)"`).FindAllStringSubmatch(m[1], -1) {
			a[p[1]] = html.UnescapeString(p[2])
		}
		if a["type"] != "checkbox" || strings.Contains(m[1], " checked") {
			form.Add(a["name"], a["value"])
		}
	}
	if len(form["left"]) != 2 || form.Get("fromlarge") != "1" {
		t.Fatalf("the page sends %v", form)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/settings/camera/window", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", srv.URL)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	after, _ := os.ReadFile(r.path)
	if res.StatusCode != http.StatusSeeOther || string(after) != string(before) {
		t.Errorf("%d, the file is now\n%s\nand was\n%s", res.StatusCode, after, before)
	}
}

func TestTheWholePictureChoiceIsSaved(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	if got := r.s.Unboxed(); !slices.Equal(got, []string{"Feeder"}) || !r.s.CameraHasLarge("Feeder") {
		t.Fatalf("a new camera: %v, large %t", got, r.s.CameraHasLarge("Feeder"))
	}
	applies := r.box.applies
	if err := r.s.KeepWholePicture("Feeder"); err != nil {
		t.Fatal(err)
	}
	if len(r.s.Unboxed()) != 0 || !r.saved(t).Cameras[0].WholePicture || !r.s.Overview().Cameras[0].WholePicture || r.box.applies != applies {
		t.Errorf("not kept, or the cameras were started again (%d)", r.box.applies-applies)
	}
	// Changing the camera on its page keeps the choice.
	f, err := r.s.Form("Feeder", "")
	if err != nil {
		t.Fatal(err)
	}
	f, err = r.s.Form("", r.s.Test(t.Context(), resubmit(f)))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.s.Save(resubmit(f)); !ok || !r.saved(t).Cameras[0].WholePicture {
		t.Error("saving the camera lost the choice")
	}
	win := core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}
	if err := r.s.SetWindows("Feeder", []core.Window{win}); err != nil || r.saved(t).Cameras[0].WholePicture {
		t.Error("a box did not take the choice back")
	}
	// A stale "Don't show again" leaves the box alone.
	if err := r.s.KeepWholePicture("Feeder"); err != nil || r.saved(t).Cameras[0].Window != win || r.saved(t).Cameras[0].WholePicture {
		t.Error("a camera with a box was changed")
	}
	if err := r.s.KeepWholePicture("gone"); err == nil {
		t.Error("a choice for no camera")
	}
}
