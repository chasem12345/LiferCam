package homeassistant

import (
	"bytes"
	"os"
	"regexp"
	"testing"
)

// The LiferCam Proxy app installs the alert blueprint. Home Assistant builds
// the app from its own folder, so the folder holds a copy.
func TestTheProxyAppCarriesTheSameBlueprint(t *testing.T) {
	read := func(path string) []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// A checkout may have turned the line endings.
		return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	}
	if !bytes.Equal(read("../../docs/blueprints/lifercam_alert.yaml"), read("../../lifercam_proxy/lifercam_alert.yaml")) {
		t.Error("lifercam_proxy/lifercam_alert.yaml is not docs/blueprints/lifercam_alert.yaml: copy it over and raise \"version\" in lifercam_proxy/config.yaml")
	}
}

// The app's one option takes a plain page address and nothing more; one slash
// at the end (as a browser's address bar shows it) is allowed and taken off.
func TestTheProxyAppTakesOnlyAPlainAddress(t *testing.T) {
	b, err := os.ReadFile("../../lifercam_proxy/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`lifercam_url: 'match\((.*)\)'`).FindSubmatch(b)
	if m == nil {
		t.Fatal("the option has no pattern")
	}
	pattern := regexp.MustCompile(string(m[1]))
	for address, ok := range map[string]bool{
		"http://192.168.1.20:8090": true, "https://birds.example": true, "http://birdbox.local:8090": true, "http://[fd00::5]:8090": true,
		"http://192.168.1.20:8090/": true, "192.168.1.20:8090": false, "ftp://192.168.1.20": false, "http://192.168.1.20:8090//": false, "http://192.168.1.20/birds": false,
		"http://user:pw@192.168.1.20": false, "http://192.168.1.20?a=1": false, "http://a b": false, "http://a;deny": false, "http://": false,
	} {
		if pattern.MatchString(address) != ok {
			t.Errorf("%q: taken %v, want %v", address, !ok, ok)
		}
	}
}
