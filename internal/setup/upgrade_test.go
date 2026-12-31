package setup

// An update must keep the owner's settings: a file as an older version wrote it
// loads with safe defaults, and saving from the page keeps what it held.

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"lifercam/internal/config"
)

// firstSettings is a settings file with the keys of the first version (commit
// 443a91f) and no others.
const firstSettings = `{
  "data": "/srv/lifercam/data",
  "models": "/srv/lifercam/models",
  "names": "/srv/lifercam/names.json",
  "species": "/srv/lifercam/species.json",
  "listen": "0.0.0.0:9000",
  "threads": 3,
  "cameras": [
    {"name": "Feeder", "url": "rtsp://viewer:old-pass@192.0.2.10/sub", "fps": 8, "maxWidth": 1280, "transport": "udp", "hwaccel": "cuda"}
  ],
  "visitGapSeconds": 45,
  "nameMin": 0.65,
  "couldBeMin": 0.3
}`

// writeOld puts an older settings file where the rig's Setup reads it.
func writeOld(t *testing.T, text string) *rig {
	t.Helper()
	r := newRig(t)
	if err := os.WriteFile(r.path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil {
		t.Fatal(err)
	}
	r.s = New(Options{Path: r.path, Config: c, Box: r.box, Place: r.place, Prober: r.probe, Log: quiet})
	return r
}

// holds says which values of old are not in the settings file any more.
func holds(t *testing.T, path, old string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var had, has map[string]any
	if err := json.Unmarshal([]byte(old), &had); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &has); err != nil {
		t.Fatal(err)
	}
	for key, want := range had {
		if key == "cameras" {
			for i, cam := range want.([]any) {
				for k, v := range cam.(map[string]any) {
					if got := has[key].([]any)[i].(map[string]any)[k]; !reflect.DeepEqual(got, v) {
						t.Errorf("camera %d, %s: it was changed", i, k)
					}
				}
			}
		} else if !reflect.DeepEqual(has[key], want) {
			t.Errorf("%s is %v, was %v", key, has[key], want)
		}
	}
}

func TestAnOlderSettingsFileLoadsWithSafeDefaults(t *testing.T) {
	r := writeOld(t, firstSettings)
	c := r.saved(t)
	if c.Clips || c.ClipMaxGB != config.DefaultClipMaxGB || c.KeepClipDays != 0 || c.KeepPictureDays != 0 || c.KeepUnnamedDays != 0 {
		t.Errorf("clips and keeping: %v %v %d %d %d", c.Clips, c.ClipMaxGB, c.KeepClipDays, c.KeepPictureDays, c.KeepUnnamedDays)
	}
	if c.MQTT.On || c.MQTT.Host != "" || c.Latitude != nil || c.Country != "" || len(c.Hosts) != 0 || c.LogLevel != config.LogInfo {
		t.Errorf("new settings came out of nowhere: %+v %q %q", c.MQTT.On, c.Country, c.LogLevel)
	}
	if cam := c.Cameras[0]; cam.LargeURL != "" || cam.Brand != "" || len(cam.Areas.List()) != 0 {
		t.Error("the camera gained settings it did not have")
	}
	// These two are on unless the file says otherwise.
	if !c.Sound || !c.SpeciesInfo {
		t.Errorf("sound %v, species text %v", c.Sound, c.SpeciesInfo)
	}
}

func TestSavingFromThePageKeepsAnOlderFilesValues(t *testing.T) {
	r := writeOld(t, firstSettings)
	for _, save := range []func() error{
		func() error { return r.s.SetKeeping(30, 7) },
		func() error { return r.s.SetClips(true, 50, 14, nil) },
		func() error { return r.s.SetSound(false) },
		func() error { return r.s.SetSpeciesInfo(false) },
		func() error { return r.s.SetLogLevel(config.LogDebug) },
		func() error { return r.s.SetPlace("US", "US-OK") },
	} {
		if err := save(); err != nil {
			t.Fatal(err)
		}
		holds(t, r.path, firstSettings)
	}
	c := r.saved(t)
	if c.KeepPictureDays != 30 || !c.Clips || c.Sound || c.SpeciesInfo || c.LogLevel != config.LogDebug || c.State != "US-OK" {
		t.Errorf("the new choices: %d %v %v %v %q %q", c.KeepPictureDays, c.Clips, c.Sound, c.SpeciesInfo, c.LogLevel, c.State)
	}
}

// A key this version does not know (from a newer one, or typed by hand) is not
// written back when the page saves; everything else is.
func TestAKeyThisVersionDoesNotKnowCostsNoOtherValue(t *testing.T) {
	text := `{"fromALaterVersion": {"a": 1}, ` + firstSettings[1:]
	r := writeOld(t, text)
	if err := r.s.SetSound(false); err != nil {
		t.Fatal(err)
	}
	holds(t, r.path, firstSettings)
	raw, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	var has map[string]any
	if err := json.Unmarshal(raw, &has); err != nil {
		t.Fatal(err)
	}
	if _, kept := has["fromALaterVersion"]; kept {
		t.Error("unknown keys are kept now: docs/updating.md says they are not")
	}
}
