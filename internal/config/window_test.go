package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lifercam/internal/core"
)

func TestAWindowThatMakesNoSenseIsRefused(t *testing.T) {
	for name, w := range map[string]core.Window{
		"left of the picture": {X0: -0.1, X1: 0.5, Y1: 1},
		"past the right":      {X1: 1.2, Y1: 1},
		"past the bottom":     {X1: 1, Y1: 1.01},
		"not a number":        {X0: math.NaN(), X1: 1, Y1: 1},
		"back to front":       {X0: 0.8, X1: 0.2, Y1: 1},
		"upside down":         {Y0: 0.8, X1: 1, Y1: 0.2},
		"no width":            {X0: 0.5, X1: 0.5, Y1: 1},
		"too narrow":          {X1: 0.24, Y1: 1},
		"too low":             {X1: 1, Y1: 0.2},
	} {
		if _, err := CheckWindow(w); err == nil {
			t.Errorf("%s: %+v was taken", name, w)
		}
	}
}

func TestAGoodWindowIsKeptAndTheWholePictureIsNone(t *testing.T) {
	for _, w := range []core.Window{
		{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85},
		{X1: 0.25, Y1: 0.25},
		{X0: 0.35, Y0: 0.75, X1: 0.6, Y1: 1}, // 0.6-0.35 is a hair under a quarter
	} {
		if got, err := CheckWindow(w); err != nil || got != w {
			t.Errorf("%+v: %+v %v", w, got, err)
		}
	}
	if got, err := CheckWindow(core.Window{X1: 1, Y1: 1}); err != nil || got != (core.Window{}) {
		t.Errorf("the whole picture came back as %+v %v", got, err)
	}
}

func TestAWindowTypedOnTheCommandLineIsChecked(t *testing.T) {
	if got, err := ParseWindow("0.2, 0.25,0.8,0.85"); err != nil || got != (core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}) {
		t.Errorf("%+v %v", got, err)
	}
	for _, text := range []string{"", "1,2,3", "0,0,1,1,1", "a,0,1,1", "0,0,0,0", "0,0,0.1,1"} {
		if _, err := ParseWindow(text); err == nil {
			t.Errorf("%q was taken", text)
		}
	}
}

func TestTheWindowSurvivesTheSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	win := core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}
	c := &Config{Cameras: []Camera{{Name: "feeder", URL: "rtsp://10.0.0.5/s1", Window: win}, {Name: "yard", URL: "rtsp://10.0.0.6/s1"}}}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cameras[0].Window != win || got.Cameras[1].Window != (core.Window{}) {
		t.Errorf("came back as %+v and %+v", got.Cameras[0].Window, got.Cameras[1].Window)
	}
	raw, _ := os.ReadFile(path)
	if n := strings.Count(string(raw), `"window"`); n != 1 {
		t.Errorf("the file names a window %d times, want only for the camera that has one", n)
	}
}

func TestASettingsFileWithNoWindowOrAWholeOneReadsAsNone(t *testing.T) {
	for name, camera := range map[string]string{
		"as written before windows": `{"name":"feeder","url":"rtsp://10.0.0.5/s1","areas":[]}`,
		"the whole picture":         `{"name":"feeder","url":"rtsp://10.0.0.5/s1","window":{"x0":0,"y0":0,"x1":1,"y1":1}}`,
	} {
		path := filepath.Join(t.TempDir(), "lifercam.json")
		os.WriteFile(path, []byte(`{"cameras":[`+camera+`]}`), 0o600)
		c, err := Load(path, false)
		if err != nil || c.Cameras[0].Window != (core.Window{}) {
			t.Errorf("%s: %v %v", name, c, err)
		}
	}
}

func TestABadWindowInTheSettingsFileIsSaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(path, []byte(`{"cameras":[{"name":"feeder","url":"rtsp://10.0.0.5/s1","window":{"x0":0.5}}]}`), 0o600)
	if _, err := Load(path, false); err == nil || !strings.Contains(err.Error(), "window of camera") {
		t.Errorf("%v", err)
	}
}

func TestANewWindowMakesACameraDifferent(t *testing.T) {
	a := Camera{Name: "feeder", URL: "rtsp://10.0.0.5/s1"}
	b := a
	b.Window = core.Window{X1: 0.5, Y1: 0.5}
	if a.SameStreams(b) {
		t.Error("the camera would not be started again")
	}
}

func TestAWindowCutFromTheLargeStreamReadsThatStream(t *testing.T) {
	win := core.Window{X0: 0.2, X1: 0.8, Y1: 1}
	large := win
	large.FromLarge = true
	for name, c := range map[string]struct {
		cam   Camera
		url   string
		width int
	}{
		"no window":            {Camera{URL: "small", LargeURL: "large"}, "small", 0},
		"a window":             {Camera{URL: "small", LargeURL: "large", Window: win}, "small", 0},
		"from the large":       {Camera{URL: "small", LargeURL: "large", Window: large}, "large", core.DetSize},
		"its own width":        {Camera{URL: "small", LargeURL: "large", Window: large, MaxWidth: 1280}, "large", 1280},
		"no large stream":      {Camera{URL: "small", Window: large, MaxWidth: 320}, "small", 320},
		"the whole picture":    {Camera{URL: "small", LargeURL: "large", Window: core.Window{FromLarge: true}}, "small", 0},
		"the whole, spelt out": {Camera{URL: "small", LargeURL: "large", Window: core.Window{X1: 1, Y1: 1, FromLarge: true}}, "small", 0},
	} {
		if url, width := c.cam.Watched(); url != c.url || width != c.width {
			t.Errorf("%s: %s at %d, want %s at %d", name, url, width, c.url, c.width)
		}
	}
	// It is kept in the settings file, and changing it starts the camera again.
	path := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(path, []byte(`{"cameras":[{"name":"feeder","url":"rtsp://10.0.0.5/s1","largeUrl":"rtsp://10.0.0.5/s0","window":{"x0":0.2,"y0":0,"x1":0.8,"y1":1,"fromLarge":true}}]}`), 0o600)
	c, err := Load(path, false)
	if err != nil || c.Cameras[0].Window != large {
		t.Fatalf("%v %+v", err, c)
	}
	a, b := c.Cameras[0], c.Cameras[0]
	b.Window.FromLarge = false
	if a.SameStreams(b) {
		t.Error("the camera would not be started again")
	}
	// A whole picture loses the mark, so the file does not keep a setting that
	// does nothing.
	if w, err := CheckWindow(core.Window{X1: 1, Y1: 1, FromLarge: true}); err != nil || w != (core.Window{}) {
		t.Errorf("%+v %v", w, err)
	}
}

func TestChoosingTheWholePictureSurvivesTheSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	c := &Config{Cameras: []Camera{{Name: "feeder", URL: "rtsp://10.0.0.5/s1", WholePicture: true}, {Name: "yard", URL: "rtsp://10.0.0.6/s1"}}}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Cameras[0].WholePicture || got.Cameras[1].WholePicture {
		t.Errorf("came back as %t and %t", got.Cameras[0].WholePicture, got.Cameras[1].WholePicture)
	}
	raw, _ := os.ReadFile(path)
	if n := strings.Count(string(raw), `"wholePicture"`); n != 1 {
		t.Errorf("the file has the key %d times, want only where it is true", n)
	}
	// It is only for the pages: no camera is started again for it.
	plain := got.Cameras[0]
	plain.WholePicture = false
	if !plain.SameStreams(got.Cameras[0]) {
		t.Error("the choice would start the camera again")
	}
	// A box takes the choice back; no box leaves it.
	cam := got.Cameras[0]
	if err := cam.SetBoxes(nil); err != nil || !cam.WholePicture {
		t.Error("no box took the choice back")
	}
	if err := cam.SetBoxes([]core.Window{{X1: 1, Y1: 1}}); err != nil || !cam.WholePicture {
		t.Error("a box that is the whole picture took the choice back")
	}
	if err := cam.SetBoxes([]core.Window{{X1: 0.5, Y1: 0.5}}); err != nil || cam.WholePicture {
		t.Error("a box left the choice standing")
	}
}
