package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadText(t *testing.T, text string) (*Config, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lifercam.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, false)
	return c, path, err
}

func TestMicsAreReadAndListenedToUnlessTheFileSaysNot(t *testing.T) {
	c, path, err := loadText(t, `{"cameras":[{"name":"feeder","url":"rtsp://cam"},{"name":"bath","url":"rtsp://cam2","listen":false},{"name":"door","url":"rtsp://cam3","listen":null}],
		"mics":[{"name":"yard","url":"rtsp://mic"},{"name":"porch","url":"alsa:plughw:CARD=Device,DEV=0"},{"name":"shed","url":"http://mic2/a","listen":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(c *Config) {
		t.Helper()
		if !c.Cameras[0].Listens() || c.Cameras[1].Listens() || !c.Cameras[2].Listens() {
			t.Errorf("cameras listen: %+v", c.Cameras)
		}
		if len(c.Mics) != 3 || !c.Mics[0].Listens() || !c.Mics[1].Listens() || c.Mics[2].Listens() {
			t.Fatalf("mics: %+v", c.Mics)
		}
		if c.Mics[0].Transport != "tcp" || c.Mics[1].Transport != "" {
			t.Errorf("transports: %q %q", c.Mics[0].Transport, c.Mics[1].Transport)
		}
		if d, usb := c.Mics[1].Device(); !usb || d != "plughw:CARD=Device,DEV=0" {
			t.Errorf("device %q %v", d, usb)
		}
	}
	check(c)
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path, false)
	if err != nil {
		t.Fatal(err)
	}
	check(again)
}

func TestAnOldFileIsSavedWithNoNewKeys(t *testing.T) {
	c, path, err := loadText(t, `{"cameras":[{"name":"feeder","url":"rtsp://cam"}]}`)
	if err != nil || !c.Cameras[0].Listens() || c.Mics != nil {
		t.Fatalf("%+v %v", c, err)
	}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"mics"`, `"listen": true`, `"listen": false`} {
		if strings.Contains(string(raw), key) {
			t.Errorf("the saved file has %s", key)
		}
	}
}

func TestNamesAndAddressesOfMicsAreChecked(t *testing.T) {
	for what, c := range map[string]struct{ text, want string }{
		"a camera's name": {`{"cameras":[{"name":"Feeder","url":"rtsp://cam"}],"mics":[{"name":"feeder","url":"rtsp://u:s3cret@mic"}]}`, "twice"},
		"a mic's name":    {`{"mics":[{"name":"a","url":"rtsp://u:s3cret@mic"},{"name":"a","url":"rtsp://u:s3cret@mic"}]}`, "twice"},
		"no name":         {`{"mics":[{"url":"rtsp://u:s3cret@mic"}]}`, "no name"},
		"no address":      {`{"mics":[{"name":"a"}]}`, "no address"},
		"no device":       {`{"mics":[{"name":"a","url":"alsa:"}]}`, "no address"},
	} {
		_, _, err := loadText(t, c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestTheSoundFilterIsSavedAndReadAndAFileWithoutItGainsNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"cameras":[{"name":"feeder","url":"rtsp://a/b"}],"mics":[{"name":"yard","url":"rtsp://c/d"}]}`)
	c, err := Load(path, false)
	if err != nil || !c.Cameras[0].Filter.Off() || !c.Mics[0].Filter.Off() {
		t.Fatal(c, err)
	}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "soundFilter") {
		t.Fatalf("a file without the key gained it:\n%s", raw)
	}
	c.Cameras[0].Filter = SoundFilter{HighpassHz: 300, Denoise: 1}
	c.Mics[0].Filter = SoundFilter{LowpassHz: 8000}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"soundFilter"`) || strings.Contains(string(raw), `"lowpassHz": 0`) {
		t.Fatalf("%s", raw)
	}
	again, err := Load(path, false)
	if err != nil || again.Cameras[0].Filter != c.Cameras[0].Filter || again.Mics[0].Filter != c.Mics[0].Filter {
		t.Fatal(again, err)
	}
	// A hand-written value within reason is kept; nonsense is refused.
	write(`{"cameras":[{"name":"feeder","url":"rtsp://a/b","soundFilter":{"highpassHz":250}}]}`)
	if c, err := Load(path, false); err != nil || c.Cameras[0].Filter.HighpassHz != 250 {
		t.Fatal(c, err)
	}
	for _, bad := range []string{`{"highpassHz":-1}`, `{"highpassHz":9000}`, `{"lowpassHz":100}`, `{"denoise":4}`} {
		for _, file := range []string{`{"cameras":[{"name":"f","url":"rtsp://u:s3cret@a/b","soundFilter":` + bad + `}]}`,
			`{"mics":[{"name":"f","url":"rtsp://u:s3cret@a/b","soundFilter":` + bad + `}]}`} {
			write(file)
			if _, err := Load(path, false); err == nil || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s: %v", bad, err)
			}
		}
	}
}
