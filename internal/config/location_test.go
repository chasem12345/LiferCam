package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheExactLocationIsPlainDecimalDegrees(t *testing.T) {
	l, err := ParseLocation(" 36.154 ", "-95.992")
	if err != nil || *l.Latitude != 36.154 || *l.Longitude != -95.992 {
		t.Fatal(l, err)
	}
	if l, err = ParseLocation("", "  "); err != nil || l.Latitude != nil || l.Longitude != nil {
		t.Fatal("two empty boxes", l, err)
	}
	for _, c := range [][2]string{
		{"36.154", ""}, {"", "-95"}, {"91", "0"}, {"-90.01", "0"}, {"0", "180.5"}, {"36,154", "-95"},
		{"36.154 N", "95 W"}, {"NaN", "0"}, {"Inf", "0"}, {"1e1", "0"}, {"0x1p-2", "0"}, {"36°", "0"},
	} {
		if _, err := ParseLocation(c[0], c[1]); err == nil {
			t.Errorf("%q %q was accepted", c[0], c[1])
		} else if strings.Contains(err.Error(), "36,154") || strings.Contains(err.Error(), "95 W") {
			t.Errorf("the error quotes what was typed: %v", err)
		}
	}
}

func TestTheExactLocationIsSavedAndReadBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	c := &Config{}
	c.Defaults()
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "latitude") {
		t.Error("a location that was never typed is in the file")
	}
	var err error
	if c.Location, err = ParseLocation("0", "-95.992"); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path, false)
	if err != nil || got.Latitude == nil || *got.Latitude != 0 || *got.Longitude != -95.992 {
		t.Fatal(got.Location, err)
	}
	if err := os.WriteFile(path, []byte(`{"latitude": 136.5, "longitude": 2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// "136.5", not "136": the message names the file, whose temporary folder has
	// random digits in it.
	if _, err := Load(path, false); err == nil || strings.Contains(err.Error(), "136.5") {
		t.Errorf("a bad location in the file: %v", err)
	}
}
