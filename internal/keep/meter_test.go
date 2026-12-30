package keep

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheSizeForTheStatusAddressNeverWaitsForAMeasurement(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewMeter(dir)
	if _, ok := m.Cached(); ok {
		t.Error("a size before anything was measured")
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if used, ok := m.Cached(); ok {
			if used != 100 {
				t.Errorf("measured %d", used)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("it was never measured")
		}
	}
}
