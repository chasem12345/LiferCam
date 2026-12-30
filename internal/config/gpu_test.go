package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheGraphicsCardSettingIsOffUnlessTheFileAsksAndOnlyThreeWordsAreTaken(t *testing.T) {
	load := func(body string) (*Config, error) {
		p := filepath.Join(t.TempDir(), "lifercam.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(p, false)
	}
	for body, want := range map[string]string{
		`{}`:                "",
		`{"gpu": ""}`:       "",
		`{"gpu": "off"}`:    GPUOff,
		`{"gpu": "finder"}`: GPUFinder,
		`{"gpu": " All "}`:  GPUAll,
	} {
		c, err := load(body)
		if err != nil || c.GPU != want {
			t.Errorf("%s: %v, want %q", body, err, want)
			continue
		}
		// Saving and reading again keeps the choice.
		p := filepath.Join(t.TempDir(), "saved.json")
		if err := Save(p, c); err != nil {
			t.Fatal(err)
		}
		if again, err := Load(p, false); err != nil || again.GPU != want {
			t.Errorf("%s: after saving %v", body, err)
		}
	}
	if _, err := load(`{"gpu": "yes"}`); err == nil || !strings.Contains(err.Error(), "gpu must be off, finder or all") {
		t.Errorf("a wrong word gave %v", err)
	}
}
