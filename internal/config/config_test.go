package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestListeningIsOnUnlessTheFileSaysOff(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	c, err := Load(p, true)
	if err != nil || !c.Sound {
		t.Fatalf("with no file: %v %v", c, err)
	}
	for text, want := range map[string]bool{`{}`: true, `{"sound": true}`: true, `{"sound": false}`: false} {
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := Load(p, false)
		if err != nil || c.Sound != want {
			t.Fatalf("%s: %v %v", text, c, err)
		}
		if err := Save(p, c); err != nil {
			t.Fatal(err)
		}
		if again, err := Load(p, false); err != nil || again.Sound != want {
			t.Errorf("%s saved and read again: %v %v", text, again, err)
		}
	}
	os.WriteFile(p, []byte(`{"sound": "yes"}`), 0o644)
	if _, err := Load(p, false); err == nil {
		t.Error("a word was taken for on or off")
	}
}

func TestCountsSetting(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "lifercam.json")
	if err := os.WriteFile(p, []byte(`{"species": "~/s.json", "counts": "~/counts/US_11.json"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p, false)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if want := filepath.Join(home, "counts", "US_11.json"); c.Counts != want {
		t.Errorf("counts %q want %q", c.Counts, want)
	}
	// Left out: stays empty (no counts, naming as before).
	os.WriteFile(p, []byte(`{}`), 0o644)
	if c, err = Load(p, false); err != nil || c.Counts != "" {
		t.Errorf("default %q, %v", c.Counts, err)
	}
}

func TestFirstSightingSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(p, []byte(`{}`), 0o644)
	c, err := Load(p, false)
	if err != nil || c.FirstMin != 0.70 || c.FirstSeconds != 2 {
		t.Errorf("defaults %v and %v, %v; want 0.70 and 2", c.FirstMin, c.FirstSeconds, err)
	}
	// A negative bar (the rule turned off) is kept as it is.
	os.WriteFile(p, []byte(`{"firstMin": -1, "firstSeconds": 5}`), 0o644)
	if c, err = Load(p, false); err != nil || c.FirstMin != -1 || c.FirstSeconds != 5 {
		t.Errorf("set %v and %v, %v; want -1 and 5", c.FirstMin, c.FirstSeconds, err)
	}
}

func TestLargeStreamSetting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(p, []byte(`{"cameras": [
		{"name": "feeder", "url": "rtsp://u:p@host/small", "largeUrl": "rtsp://u:p@host/large"},
		{"name": "pond", "url": "rtsp://u:p@host2/only"}]}`), 0o644)
	c, err := Load(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if cam, ok := c.Camera("feeder"); !ok || cam.URL != "rtsp://u:p@host/small" || cam.LargeURL != "rtsp://u:p@host/large" {
		t.Errorf("feeder read as %+v", cam)
	}
	if cam, ok := c.Camera("pond"); !ok || cam.LargeURL != "" {
		t.Errorf("a camera with one stream has a large stream: %+v", cam)
	}
}

func TestPlaceSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(p, []byte(`{"models": "/m", "country": " us ", "state": "us-ok"}`), 0o644)
	c, err := Load(p, false)
	if err != nil || c.Country != "US" || c.State != "US-OK" {
		t.Fatalf("country %q, state %q, %v", c.Country, c.State, err)
	}
	// The pack is looked for beside the models unless the file says where.
	if want := filepath.Join("/m", "places.pack"); c.Places != want {
		t.Errorf("places %q want %q", c.Places, want)
	}
	os.WriteFile(p, []byte(`{"country": "US", "places": "~/p/places.pack"}`), 0o644)
	home, _ := os.UserHomeDir()
	if c, err = Load(p, false); err != nil || c.Places != filepath.Join(home, "p", "places.pack") || c.State != "" {
		t.Errorf("places %q, state %q, %v", c.Places, c.State, err)
	}
	// A state needs its country, and is written with it.
	for _, bad := range []string{`{"state": "US-OK"}`, `{"country": "US", "state": "OK"}`, `{"country": "CA", "state": "US-OK"}`} {
		os.WriteFile(p, []byte(bad), 0o644)
		if _, err := Load(p, false); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestSavedSettingsLoadBackTheSame(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "lifercam.json")
	want := &Config{
		Data: filepath.Join(dir, "data"), Models: filepath.Join(dir, "models"), Names: filepath.Join(dir, "names.json"),
		Species: filepath.Join(dir, "species.txt"), Counts: filepath.Join(dir, "counts.json"),
		Country: "US", State: "US-OK", Places: filepath.Join(dir, "places.pack"),
		Listen: "127.0.0.1:9000", Hosts: []string{"birdbox.lan"}, Threads: 3,
		VisitGapSeconds: 45, NameMin: 0.6, CouldBeMin: 0.3, FirstMin: -1, FirstSeconds: 4, ClipMaxGB: 20, LogLevel: LogDebug, SoundModel: SoundBirdnet3,
		MQTT: MQTT{On: true, Host: "192.168.1.5", Port: 8883, TLS: true, User: "cam", Password: "s3cret pw",
			Prefix: "homeassistant", PageURL: "http://192.168.1.20:8090"},
		Cameras: []Camera{
			{Name: "feeder", URL: "rtsp://u:p@10.0.0.5/s1", LargeURL: "rtsp://u:p@10.0.0.5/s0", FPS: 7.5, MaxWidth: 1280, Transport: "udp", HWAccel: "cuda"},
			{Name: "yard", URL: "rtsp://10.0.0.6/s1", FPS: 5, Transport: "tcp"},
		},
	}
	if err := Save(p, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loaded back\n%+v\nwant\n%+v", got, want)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("the file's mode is %v, %v; want 0600", st.Mode(), err)
		}
	}
	// Saving again replaces the file and leaves no temporary file behind.
	want.Cameras = want.Cameras[:1]
	if err := Save(p, want); err != nil {
		t.Fatal(err)
	}
	if got, _ = Load(p, false); !reflect.DeepEqual(got, want) {
		t.Errorf("after a second save: %+v", got)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "*"))
	if len(left) != 1 {
		t.Errorf("the folder holds %v, want only the settings file", left)
	}
}

func TestSavingNothingIsAnError(t *testing.T) {
	if err := Save(filepath.Join(t.TempDir(), "x.json"), nil); err == nil {
		t.Error("saving no settings was accepted")
	}
}

func TestASaveThatFailsDoesNotQuoteTheSettings(t *testing.T) {
	dir := t.TempDir()
	// A file where the folder should be: the save cannot be made.
	blocker := filepath.Join(dir, "blocker")
	os.WriteFile(blocker, []byte("x"), 0o600)
	c := &Config{Cameras: []Camera{{Name: "a", URL: "rtsp://user:secret@host/x"}}}
	err := Save(filepath.Join(blocker, "lifercam.json"), c)
	if err == nil {
		t.Fatal("the save went through")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("the error quotes the settings: %v", err)
	}
}

func TestHowLongPicturesAreKeptIsSavedAndChecked(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	c, err := Load(p, true)
	if err != nil || c.KeepPictureDays != NewKeepPictureDays || c.KeepUnnamedDays != NewKeepUnnamedDays || !c.Clips || c.ClipMaxGB != DefaultClipMaxGB {
		t.Fatalf("a new install starts with %+v, %v", c, err)
	}
	// A file that exists and says nothing keeps everything and saves no clips.
	if err := os.WriteFile(p, []byte(`{"cameras":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(p, true); err != nil || c.KeepPictureDays != 0 || c.KeepUnnamedDays != 0 || c.Clips {
		t.Fatalf("a file that leaves them out gives %+v, %v; want 0, 0 and no clips", c, err)
	}
	for _, days := range []int{0, 14, MaxKeepPictureDays} {
		c.KeepPictureDays = days
		if err := Save(p, c); err != nil {
			t.Fatal(err)
		}
		if got, err := Load(p, false); err != nil || got.KeepPictureDays != days {
			t.Errorf("saved %d, loaded %v, %v", days, got, err)
		}
	}
	for _, bad := range []string{"-1", "3651", "1.5"} {
		if err := os.WriteFile(p, []byte(`{"keepPictureDays": `+bad+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p, false); err == nil {
			t.Errorf("%s days was accepted", bad)
		}
	}
}

func TestTheClipSettingsAreSavedAndChecked(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	c, err := Load(p, true)
	if err != nil || !c.Clips || c.ClipMaxGB != 20 || c.KeepClipDays != 0 {
		t.Fatalf("a new install starts with %+v, %v", c, err)
	}
	c.Clips, c.ClipMaxGB, c.KeepClipDays = true, 100, 30
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(p, false); err != nil || !got.Clips || got.ClipMaxGB != 100 || got.KeepClipDays != 30 {
		t.Errorf("loaded %+v, %v", got, err)
	}
	for _, bad := range []string{`"clipMaxGB": -1`, `"clipMaxGB": 0.5`, `"clipMaxGB": 2001`, `"keepClipDays": -1`, `"keepClipDays": 3651`} {
		if err := os.WriteFile(p, []byte("{"+bad+"}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p, false); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestHomeAssistantSettingsAreOffUntilTurnedOnAndCheckedWhenRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	os.WriteFile(p, []byte(`{}`), 0o600)
	c, err := Load(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.MQTT != (MQTT{Port: 1883, Prefix: "homeassistant"}) {
		t.Errorf("defaults %+v", c.MQTT)
	}
	os.WriteFile(p, []byte(`{"mqtt": {"on": true, "host": " broker.lan ", "pageUrl": "http://box:8090/"}}`), 0o600)
	if c, err = Load(p, false); err != nil || c.MQTT.Host != "broker.lan" || c.MQTT.PageURL != "http://box:8090" {
		t.Errorf("%+v, %v", c, err)
	}
	for _, bad := range []string{
		`{"on": true}`,
		`{"host": "mqtt://broker"}`,
		`{"host": "broker:1883"}`,
		`{"host": "b", "port": 70000}`,
		`{"host": "b", "port": -1}`,
		`{"host": "b", "password": "hunter2secret"}`,
		`{"host": "b", "prefix": "a/#"}`,
		`{"host": "b", "prefix": "/homeassistant"}`,
		`{"host": "b", "pageUrl": "192.168.1.20:8090"}`,
		`{"host": "b", "pageUrl": "http://me:hunter2secret@box"}`,
		`{"host": "b", "pageUrl": "javascript:alert(1)"}`,
	} {
		os.WriteFile(p, []byte(`{"mqtt": `+bad+`}`), 0o600)
		_, err := Load(p, false)
		if err == nil {
			t.Errorf("%s was accepted", bad)
		} else if strings.Contains(err.Error(), "hunter2secret") {
			t.Errorf("the error quotes the password: %v", err)
		}
	}
}
