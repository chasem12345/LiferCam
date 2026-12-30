package config

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/core"
)

func box(name string) core.Area { return core.Area{Name: name, X0: 0.1, Y0: 0.2, X1: 0.5, Y1: 0.6} }

func TestAreasThatMakeNoSenseAreRefused(t *testing.T) {
	bad := map[string][]core.Area{
		"too many":      {box("a"), box("b"), box("c"), box("d"), box("e"), box("f"), box("g"), box("h"), box("i")},
		"no name":       {box("  ")},
		"a long name":   {box(strings.Repeat("é", 31))},
		"a line break":  {box("a\nb")},
		"one name used": {box("Bath"), box("bath")},
		"outside":       {{Name: "a", X0: -0.1, Y0: 0, X1: 1, Y1: 1}},
		"past the end":  {{Name: "a", X0: 0, Y0: 0, X1: 1.01, Y1: 1}},
		"not a number":  {{Name: "a", X0: math.NaN(), Y0: 0, X1: 1, Y1: 1}},
		"inside out":    {{Name: "a", X0: 0.6, Y0: 0, X1: 0.5, Y1: 1}},
		"a speck":       {{Name: "a", X0: 0.5, Y0: 0.5, X1: 0.501, Y1: 0.9}},
	}
	for what, list := range bad {
		if _, err := CheckAreas(list); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	got, err := CheckAreas([]core.Area{box("  Feeder "), box(strings.Repeat("é", 30))})
	if err != nil || got[0].Name != "Feeder" {
		t.Errorf("good areas: %v %v", got, err)
	}
}

func TestAreasSurviveTheSettingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	list := []core.Area{box("Feeder"), box("<b>Bath</b>")}
	c := &Config{Cameras: []Camera{{Name: "feeder", URL: "rtsp://10.0.0.5/s1", Areas: NewAreas(list)}, {Name: "yard", URL: "rtsp://10.0.0.6/s1"}}}
	c.Defaults()
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Cameras[0].Areas.List(), list) || got.Cameras[1].Areas != "" {
		t.Errorf("came back as %q and %q", got.Cameras[0].Areas, got.Cameras[1].Areas)
	}

	// A hand-written area that makes no sense is said, not used.
	c.Cameras[0].Areas = NewAreas([]core.Area{{Name: "x", X0: 0, Y0: 0, X1: 7, Y1: 1}})
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, false); err == nil || !strings.Contains(err.Error(), "areas") {
		t.Errorf("loaded anyway: %v", err)
	}
}

func TestAreasDoNotMakeACameraDifferent(t *testing.T) {
	a := Camera{Name: "feeder", URL: "rtsp://10.0.0.5/s1"}
	b := a
	b.Areas = NewAreas([]core.Area{box("Feeder")})
	if !a.SameStreams(b) {
		t.Error("areas alone count as a change")
	}
	b.URL = "rtsp://10.0.0.5/s2"
	if a.SameStreams(b) {
		t.Error("another address does not")
	}
}
