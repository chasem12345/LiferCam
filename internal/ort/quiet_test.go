package ort

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Microsoft's builds of ONNX Runtime send usage events to Microsoft and keep a
// device id and a cache in the home folder unless told not to before they
// start. LiferCam must send nothing and leave nothing there. The check runs in
// a process of its own with an empty home: after the library has made its
// environment, the home is still empty.
func TestOnnxRuntimeLeavesNothingBehindAndIsToldNotToReport(t *testing.T) {
	if os.Getenv("LIFERCAM_ORT_QUIET_CHILD") == "1" {
		if err := load(); err != nil {
			t.Fatal(err)
		}
		if !quiet() {
			t.Fatal("ORT_DISABLE_TELEMETRY is not set for the library")
		}
		return
	}
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOnnxRuntimeLeavesNothingBehindAndIsToldNotToReport$", "-test.count=1")
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME", "XDG_CACHE_HOME", "ORT_DISABLE_TELEMETRY":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "LIFERCAM_ORT_QUIET_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the child failed: %v\n%s", err, out)
	}
	var left []string
	filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error { //nolint:errcheck // a walk of a temp folder
		if p != home {
			left = append(left, strings.TrimPrefix(p, home))
		}
		return nil
	})
	if len(left) > 0 {
		t.Fatalf("ONNX Runtime wrote into the home folder: %v", left)
	}
}
