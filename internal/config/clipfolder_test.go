package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheClipFolderMustBeAWholePath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lifercam.json")
	c, err := Load(p, true)
	if err != nil || c.ClipFolder != "" {
		t.Fatalf("a new install: %q %v", c.ClipFolder, err)
	}
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p); strings.Contains(string(raw), "clipFolder") {
		t.Error("an empty clip folder is written")
	}
	dir := t.TempDir()
	c.ClipFolder = dir
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	// It need not be there when the file is read: a share may be down.
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(p, false); err != nil || got.ClipFolder != dir {
		t.Errorf("loaded %v, %v", got, err)
	}
	for _, bad := range []string{`"clips"`, `"./clips"`, `"../clips"`} {
		if err := os.WriteFile(p, []byte(`{"clipFolder": `+bad+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p, false); err == nil || !strings.Contains(err.Error(), "clipFolder") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
