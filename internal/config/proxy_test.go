package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProxyFromIsOneIPAddress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifercam.json")
	for value, ok := range map[string]bool{"": true, "192.168.1.5": true, "fd00::5": true,
		"homeassistant.local": false, "192.168.1.5:8123": false, "192.168.1.0/24": false} {
		if err := os.WriteFile(path, []byte(`{"proxyFrom":"`+value+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, false); (err == nil) != ok {
			t.Errorf("%q: %v", value, err)
		}
	}
}
