package hires

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A clip cut from a real camera must have the camera's sound in it. Generated
// streams cannot stand in for this: the fault it guards against (sound packets
// with no key mark, which ffmpeg's copy drops) only shows on a camera that
// sends them so. It runs when LIFERCAM_TEST_CAMERA names a file whose first
// line is the address of a camera that has sound; the address is kept in a
// file so that it is never on a command line or in the test's output.
func TestAClipFromARealCameraHasItsSound(t *testing.T) {
	need(t)
	file := os.Getenv("LIFERCAM_TEST_CAMERA")
	if file == "" {
		t.Skip("LIFERCAM_TEST_CAMERA is not set: skipping the clip test on a real camera (it should name a file holding the camera's address)")
	}
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	url, _, _ := strings.Cut(strings.TrimSpace(string(text)), "\n")
	url = strings.TrimSpace(url)

	ctx := context.Background()
	ring, err := OpenRing(ctx, RingOptions{URL: url, Dir: t.TempDir(), Sound: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	defer ring.Close()
	deadline := time.Now().Add(60 * time.Second)
	for {
		ring.mu.Lock()
		n, held := len(ring.segs), 0.0
		if n > 0 {
			held = ring.segs[n-1].end - ring.segs[0].start
		}
		ring.mu.Unlock()
		if held >= 12 {
			break
		}
		if time.Now().After(deadline) {
			_, restarts, last := ring.Stats()
			t.Fatalf("the ring holds %d files (%.0f s) after a minute (%d restarts, last error %q)", n, held, restarts, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
	now := time.Now()
	path, done, err := ring.Cut(ctx, now.Add(-8*time.Second), now.Add(-4*time.Second), now.Add(-6*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	p := probeClip(t, path)
	if p.video == "" || p.audio == "" {
		t.Fatalf("the clip has video %q and sound %q", p.video, p.audio)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0", "-count_packets",
		"-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	packets, _ := strconv.Atoi(strings.Trim(strings.TrimSpace(string(out)), ","))
	// Sound for most of the clip: at 16 kHz AAC that is about 16 packets a
	// second, and no camera sends fewer than 8.
	if float64(packets) < p.seconds*8*0.6 {
		t.Fatalf("the clip is %.1f s long and has %d packets of sound (ffprobe said %q)", p.seconds, packets, strings.TrimSpace(string(out)))
	}
	t.Logf("clip: %.1f s, video %s, sound %s, %d packets of sound", p.seconds, p.video, p.audio, packets)
}
