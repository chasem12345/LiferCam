package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/core"
)

var (
	leftWindow  = core.Window{X0: 0.25, Y0: 0.34, X1: 0.52, Y1: 0.86}
	rightWindow = core.Window{X0: 0.47, Y0: 0.34, X1: 0.72, Y1: 0.86}
)

func loadCamera(t *testing.T, keys string) (Camera, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(path, []byte(`{"cameras":[{"name":"feeder","url":"rtsp://10.0.0.5/s1",`+keys+`}]}`), 0o600)
	c, err := Load(path, false)
	if err != nil {
		return Camera{}, err
	}
	return c.Cameras[0], nil
}

const (
	leftJSON  = `{"x0":0.25,"y0":0.34,"x1":0.52,"y1":0.86}`
	rightJSON = `{"x0":0.47,"y0":0.34,"x1":0.72,"y1":0.86}`
)

func TestTheOldAndTheNewWindowKeysAreRead(t *testing.T) {
	both := []core.Window{leftWindow, rightWindow}
	for name, c := range map[string]struct {
		keys string
		want []core.Window
	}{
		"the old key":                   {`"window":` + leftJSON, []core.Window{leftWindow}},
		"the old key and an empty list": {`"window":` + leftJSON + `,"windows":[]`, []core.Window{leftWindow}},
		"a list":                        {`"windows":[` + leftJSON + `,` + rightJSON + `]`, both},
		"a list of one":                 {`"windows":[` + rightJSON + `]`, []core.Window{rightWindow}},
		"neither":                       {`"fps":5`, nil},
	} {
		cam, err := loadCamera(t, c.keys)
		if err != nil || !slices.Equal(cam.Boxes(), c.want) {
			t.Errorf("%s: %+v %v", name, cam.Boxes(), err)
		}
	}
}

func TestAListOfWindowsThatMakesNoSenseIsSaid(t *testing.T) {
	five := strings.Repeat(leftJSON+",", 4) + leftJSON
	for name, c := range map[string]struct{ keys, say string }{
		"five":            {`"windows":[` + five + `]`, "at most 4 boxes"},
		"one too small":   {`"windows":[` + leftJSON + `,{"x0":0,"y0":0,"x1":0.1,"y1":1}]`, "too small"},
		"the whole among": {`"windows":[` + leftJSON + `,{"x0":0,"y0":0,"x1":1,"y1":1}]`, "only one"},
		"both keys":       {`"window":` + leftJSON + `,"windows":[` + rightJSON + `]`, `both "window" and "windows"`},
	} {
		if _, err := loadCamera(t, c.keys); err == nil || !strings.Contains(err.Error(), c.say) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOneWindowIsSavedUnderTheOldKeyAndMoreUnderTheNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	for n, list := range [][]core.Window{{leftWindow}, {leftWindow, rightWindow}, {leftWindow, rightWindow, leftWindow, rightWindow}} {
		cam := Camera{Name: "feeder", URL: "rtsp://10.0.0.5/s1"}
		if err := cam.SetBoxes(list); err != nil {
			t.Fatal(err)
		}
		if err := Save(path, &Config{Cameras: []Camera{cam}}); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(path)
		one, several := strings.Count(string(raw), `"window":`), strings.Count(string(raw), `"windows":`)
		if single := len(list) == 1; (one == 1) != single || (several == 1) == single {
			t.Errorf("case %d: the file is %s", n, raw)
		}
		got, err := Load(path, false)
		if err != nil || !slices.Equal(got.Cameras[0].Boxes(), list) {
			t.Errorf("case %d: %v %+v", n, err, got)
		}
	}
}

func TestSeveralWindowsAndTheCameraAsAWhole(t *testing.T) {
	a := Camera{Name: "feeder", URL: "small", LargeURL: "large"}
	if err := a.SetBoxes([]core.Window{leftWindow, rightWindow}); err != nil {
		t.Fatal(err)
	}
	if url, width := a.Watched(); url != "small" || width != 0 {
		t.Errorf("%s at %d", url, width)
	}
	large := rightWindow
	large.FromLarge = true
	b := a
	if err := b.SetBoxes([]core.Window{leftWindow, large}); err != nil {
		t.Fatal(err)
	}
	if url, width := b.Watched(); url != "large" || width != core.DetSize {
		t.Errorf("one box from the large stream: %s at %d", url, width)
	}
	if a.SameStreams(b) {
		t.Error("the camera would not be started again")
	}
}

func TestSeveralWindowsTypedOnTheCommandLine(t *testing.T) {
	got, err := ParseWindows("0.25,0.34,0.52,0.86;0.47,0.34,0.72,0.86")
	if err != nil || !slices.Equal(got, []core.Window{leftWindow, rightWindow}) {
		t.Errorf("%+v %v", got, err)
	}
	for _, text := range []string{"", "0,0,0.5,0.5;", "0,0,0.5,0.5;0,0,0.1,1", strings.Repeat("0,0,0.5,0.5;", 4) + "0,0,0.5,0.5"} {
		if _, err := ParseWindows(text); err == nil {
			t.Errorf("%q was taken", text)
		}
	}
}
