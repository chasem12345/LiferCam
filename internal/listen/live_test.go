package listen

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/sound"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
}

func runFFmpeg(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
}

func readAll(t *testing.T, path string) (int, error) {
	t.Helper()
	s, err := ffmpegOpener("ffmpeg")(context.Background(), Camera{URL: "file:" + path})
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, s)
	if err != nil {
		t.Fatal(err)
	}
	return int(n), s.Wait()
}

func TestFFmpegGivesSoundAt32kHzAndSaysWhenThereIsNone(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	tone, silent := filepath.Join(dir, "tone.m4a"), filepath.Join(dir, "picture.mkv")
	runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=2000:sample_rate=16000:duration=3", "-c:a", "aac", tone)
	runFFmpeg(t, "-f", "lavfi", "-i", "testsrc=size=64x64:duration=1", "-c:v", "mpeg4", silent)
	n, err := readAll(t, tone)
	// 3 s of 16-bit mono at 32 kHz, give or take what AAC pads.
	if err != nil || n < 2*sound.SampleRate*3 || n > 2*sound.SampleRate*32/10 {
		t.Errorf("%d bytes, %v", n, err)
	}
	if n, err := readAll(t, silent); n != 0 || !errors.Is(err, ErrNoSound) {
		t.Errorf("a stream with no sound: %d bytes, %v", n, err)
	}
}

// This test needs a real RTSP server and the real model. It runs when
// LIFERCAM_MEDIAMTX names a MediaMTX binary, LIFERCAM_SOUND_MODELS the folder
// of the sound model and LIFERCAM_SOUND_FILE a recording with a bird in it.
func TestListeningToAStreamThroughAStop(t *testing.T) {
	needFFmpeg(t)
	bin, models, file := os.Getenv("LIFERCAM_MEDIAMTX"), os.Getenv("LIFERCAM_SOUND_MODELS"), os.Getenv("LIFERCAM_SOUND_FILE")
	if bin == "" || models == "" || file == "" {
		t.Skip("LIFERCAM_MEDIAMTX, LIFERCAM_SOUND_MODELS or LIFERCAM_SOUND_FILE is not set: skipping the live test of listening")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	dir := t.TempDir()
	conf := filepath.Join(dir, "mediamtx.yml")
	if err := os.WriteFile(conf, []byte("logLevel: error\nrtspAddress: "+addr+"\nrtspTransports: [tcp]\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\npaths:\n  all_others:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := exec.Command(bin, conf)
	server.Dir = dir
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { server.Process.Kill(); server.Wait() }() //nolint:errcheck
	time.Sleep(time.Second)
	url := "rtsp://" + addr + "/cam"
	publish := func() (stop func()) {
		cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-re", "-stream_loop", "-1", "-i", file,
			"-c:a", "aac", "-ar", "16000", "-ac", "1", "-f", "rtsp", "-rtsp_transport", "tcp", url)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		return func() { cmd.Process.Kill(); cmd.Wait() } //nolint:errcheck
	}

	var mu sync.Mutex
	var saved []sound.Run
	stop := publish()
	h := New(Options{Dir: models, On: true, BackoffMin: time.Second, BackoffMax: 2 * time.Second,
		Load: func(d string) (Model, error) { return sound.Load(d, sound.Options{Threads: 1}) },
		Save: func(_ string, runs []sound.Run) error {
			mu.Lock()
			defer mu.Unlock()
			saved = append(saved, runs...)
			return nil
		},
		Log: slog.Default()})
	defer h.Close()
	e := h.Open(context.Background(), Camera{Name: "feeder", URL: url}, func(s string) string { return strings.ReplaceAll(s, addr, "(address)") })
	wait := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("it never came to be that %s: %+v", what, e.Health())
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	runs := func() int { mu.Lock(); defer mu.Unlock(); return len(saved) }
	wait("a bird is heard", 90*time.Second, func() bool { return e.Health().Windows >= 10 && runs() > 0 })
	stop()
	wait("the stop is noticed", 60*time.Second, func() bool { return e.Health().State == NotListening })
	before := e.Health().Windows
	defer publish()()
	wait("it listens again", 90*time.Second, func() bool { return e.Health().Windows >= before+6 && e.Health().State == Listening })
	e.Close()
	mu.Lock()
	defer mu.Unlock()
	for _, r := range saved {
		// Sound that arrives in a burst, as at the start, can put a run's start a
		// few seconds late.
		if d := r.End.Sub(r.Start) - (r.To - r.From); d < -6*time.Second || d > 2*time.Second || r.End.After(time.Now().Add(time.Second)) || time.Since(r.Start) > 5*time.Minute {
			t.Errorf("a run with a time that cannot be: %+v", r)
		}
		t.Logf("heard %s %.3f, %v long", r.ID, r.P, r.To-r.From)
	}
	if h := e.Health(); h.Dropped != 0 {
		t.Errorf("%d windows dropped", h.Dropped)
	}
}
