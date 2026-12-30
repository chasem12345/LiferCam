package listen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/capture"
)

// freePort is a port from the range kept for tests.
func freePort(t *testing.T, from int) int {
	t.Helper()
	for p := from; p < 8350; p++ {
		if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			l.Close()
			return p
		}
	}
	t.Fatal("no free port")
	return 0
}

// This test needs a real RTSP server. It runs only when LIFERCAM_MEDIAMTX names
// a MediaMTX binary. The server says how many read the stream.
func TestLiveListeningHoldsOneReaderOnTheStream(t *testing.T) {
	needFFmpeg(t)
	bin := os.Getenv("LIFERCAM_MEDIAMTX")
	if bin == "" {
		t.Skip("LIFERCAM_MEDIAMTX is not set: skipping the live test of the shared connection (it should name a MediaMTX binary)")
	}
	port := freePort(t, 8300)
	api := freePort(t, port+1)
	dir := t.TempDir()
	conf := filepath.Join(dir, "mediamtx.yml")
	yml := fmt.Sprintf("logLevel: error\nrtspAddress: 127.0.0.1:%d\nrtspTransports: [tcp]\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\napi: yes\napiAddress: 127.0.0.1:%d\npaths:\n  all_others:\n", port, api)
	if err := os.WriteFile(conf, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	server := exec.Command(bin, conf)
	server.Dir, server.Stdout, server.Stderr = dir, &said, &said
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		server.Process.Kill()
		server.Wait() //nolint:errcheck
		if t.Failed() {
			t.Logf("MediaMTX said:\n%s", said.String())
		}
	}()
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/cam", port)
	readers := func() int {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/v3/paths/list", api))
		if err != nil {
			return -1
		}
		defer res.Body.Close()
		var list struct {
			Items []struct {
				Name    string `json:"name"`
				Readers []any  `json:"readers"`
			} `json:"items"`
		}
		if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&list) != nil {
			return -1
		}
		for _, p := range list.Items {
			if p.Name == "cam" {
				return len(p.Readers)
			}
		}
		return 0
	}
	wait := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("it never came to be that %s (%d readers)", what, readers())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	// stays counts the readers over three seconds and wants n every time.
	stays := func(when string, n int) {
		t.Helper()
		for range 30 {
			if got := readers(); got != n {
				t.Fatalf("%s: %d readers, want %d", when, got, n)
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("%s: %d reader(s) on the stream", when, n)
	}
	publish := func() (stop func()) {
		cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
			"-re", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=16000",
			"-c:a", "aac", "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p",
			"-f", "rtsp", "-rtsp_transport", "tcp", url)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		stop = func() {
			if !stopped {
				stopped = true
				cmd.Process.Kill()
				cmd.Wait() //nolint:errcheck
			}
		}
		t.Cleanup(stop)
		wait("the stream is up", 15*time.Second, func() bool {
			return exec.Command("ffprobe", "-v", "error", "-rtsp_transport", "tcp", url).Run() == nil
		})
		return stop
	}
	stop := publish()

	models := t.TempDir()
	soundFiles(t, models)
	var closed atomic.Int64
	hub := func(on bool) *Hub {
		h := New(Options{Dir: models, On: on, BackoffMin: time.Second, BackoffMax: 2 * time.Second,
			Load: func(string) (Model, error) { return fakeModel{closed: &closed}, nil }})
		t.Cleanup(h.Close)
		return h
	}
	var frames atomic.Int64
	watch := func(sink capture.SoundSink) (end func()) {
		var src *capture.Source
		wait("the camera opens", 20*time.Second, func() bool {
			var err error
			src, err = capture.Open(context.Background(), capture.Options{Camera: "feeder", URL: url, FPS: 5, Sound: sink,
				StallTimeout: 5 * time.Second, BackoffMin: 200 * time.Millisecond, BackoffMax: time.Second})
			return err == nil
		})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for f := range src.Frames() {
				frames.Add(1)
				f.Release()
			}
		}()
		return func() { src.Close(); <-done }
	}
	hide := func(s string) string { return s }
	more := func(e *Ear, what string) {
		t.Helper()
		w, f := e.Health().Windows, frames.Load()
		wait(what, 40*time.Second, func() bool {
			h := e.Health()
			return h.State == Listening && h.Windows >= w+2 && frames.Load() >= f+10
		})
	}

	// Before: the ear with an ffmpeg of its own.
	h := hub(true)
	end := watch(nil)
	ear := h.Open(context.Background(), Camera{Name: "feeder", URL: url}, hide)
	more(ear, "pictures and sound come")
	stays("with a connection for each", 2)
	ear.Close()
	end()
	wait("the server is empty", 10*time.Second, func() bool { return readers() == 0 })

	// After: the ear listens through the watcher.
	h = hub(true)
	ear = h.Open(context.Background(), Camera{Name: "feeder", URL: url, Shared: h.Shared("feeder")}, hide)
	end = watch(h.Shared("feeder"))
	more(ear, "pictures and sound come from one connection")
	stays("listening through the watcher", 1)

	stop()
	wait("the stop is noticed", 30*time.Second, func() bool { return ear.Health().State == NotListening })
	stop = publish()
	more(ear, "it listens again")
	stays("after the camera came back", 1)

	h.SetOn(false)
	wait("it stops listening", 5*time.Second, func() bool { return ear.Health().Why == WhyOff })
	ear.Close()
	end()
	wait("the server is empty", 10*time.Second, func() bool { return readers() == 0 })

	// Listening switched on while the camera is already watched.
	h = hub(false)
	ear = h.Open(context.Background(), Camera{Name: "feeder", URL: url, Shared: h.Shared("feeder")}, hide)
	end = watch(h.Shared("feeder"))
	f := frames.Load()
	wait("pictures come", 20*time.Second, func() bool { return frames.Load() >= f+10 })
	stays("with listening off", 1)
	h.SetOn(true)
	more(ear, "it listens after it is switched on")
	stays("after listening was switched on", 1)
	ear.Close()
	end()

	// A reader of the sound that never reads: the pictures keep their pace.
	h = hub(true)
	s := h.Shared("stuck")
	end = watch(s)
	defer end()
	wait("the sound runs", 20*time.Second, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.run != nil })
	if _, err := s.open(context.Background()); err != nil {
		t.Fatal(err)
	}
	f = frames.Load()
	time.Sleep(14 * time.Second) // past the ten seconds that may wait
	n := frames.Load() - f
	t.Logf("sound never read for 14 s: %d frames, %d bytes of sound dropped", n, s.Dropped())
	if n < 60 || s.Dropped() == 0 {
		t.Errorf("%d frames in 14 s at 5 a second, %d bytes dropped", n, s.Dropped())
	}
}
