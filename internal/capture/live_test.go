package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests need a real RTSP server. They run only when LIFERCAM_MEDIAMTX
// names a MediaMTX binary (https://github.com/bluenviron/mediamtx, MIT
// licence, one file); otherwise they say so and skip.

func mediamtx(t *testing.T) int {
	t.Helper()
	need(t)
	bin := os.Getenv("LIFERCAM_MEDIAMTX")
	if bin == "" {
		t.Skip("LIFERCAM_MEDIAMTX is not set: skipping the live RTSP tests (it should name a MediaMTX binary)")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	conf := filepath.Join(t.TempDir(), "mediamtx.yml")
	yml := fmt.Sprintf(`logLevel: warn
rtsp: yes
rtspAddress: 127.0.0.1:%d
rtspTransports: [tcp]
rtmp: no
hls: no
webrtc: no
srt: no
moq: no
api: no
metrics: no
pprof: no
playback: no
paths:
  all_others:
`, port)
	if err := os.WriteFile(conf, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	cmd := exec.Command(bin, conf)
	cmd.Dir = t.TempDir() // MediaMTX writes auto.crt and auto.key into its working folder
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("could not start MediaMTX at %s: %v", bin, err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Logf("MediaMTX said:\n%s", logs.String())
		}
	})
	for i := 0; i < 100; i++ {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 100*time.Millisecond)
		if err == nil {
			c.Close()
			return port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("MediaMTX did not start listening on port %d:\n%s", port, logs.String())
	return 0
}

// publish starts an endless generated picture-and-sound stream on the server.
// The returned function stops it.
func publish(t *testing.T, port int, audio bool) (stop func()) {
	t.Helper()
	args := []string{"-v", "error", "-nostdin", "-re", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25"}
	if audio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=16000", "-c:a", "aac")
	}
	args = append(args, "-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p",
		"-f", "rtsp", "-rtsp_transport", "tcp", fmt.Sprintf("rtsp://127.0.0.1:%d/test", port))
	cmd := exec.Command("ffmpeg", args...)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			cmd.Process.Kill()
			<-done
		}
	}
	t.Cleanup(stop)
	// Wait until the stream can be probed.
	o := Options{FFprobe: "ffprobe", Transport: "tcp"}
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/test", port)
	for i := 0; i < 60; i++ {
		select {
		case <-done:
			t.Fatalf("the publisher ended: %s", logs.String())
		default:
		}
		if _, err := probe(context.Background(), &o, url, true); err == nil {
			return stop
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("the stream never came up: %s", logs.String())
	return stop
}

func TestLiveFramesAndReconnect(t *testing.T) {
	port := mediamtx(t)
	stop := publish(t, port, false)
	url := fmt.Sprintf("rtsp://cam:livepass@127.0.0.1:%d/test", port)
	// MediaMTX has no authentication configured, so any user and password
	// are accepted; they are there to prove they never show up.
	s, err := Open(context.Background(), Options{Camera: "live", URL: url, FPS: 5,
		StallTimeout: 4 * time.Second, BackoffMin: 200 * time.Millisecond, BackoffMax: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// A consumer that never stops reading, like the real program: it checks
	// every frame as it arrives and keeps the newest index.
	var (
		mu       sync.Mutex
		last     = int64(-1)
		count    int
		problems []string
	)
	go func() {
		for f := range s.Frames() {
			mu.Lock()
			if f.Index <= last {
				problems = append(problems, fmt.Sprintf("index %d after %d", f.Index, last))
			}
			if age := time.Since(f.Time); age < 0 || age > 3*time.Second {
				problems = append(problems, fmt.Sprintf("frame %d is %v old", f.Index, age))
			}
			if f.W != 640 || f.H != 360 || len(f.RGB) != 640*360*3 {
				problems = append(problems, fmt.Sprintf("frame is %dx%d", f.W, f.H))
			}
			last = f.Index
			count++
			mu.Unlock()
			f.Release()
		}
	}()
	waitFor := func(n int, within time.Duration) {
		t.Helper()
		mu.Lock()
		target := count + n
		mu.Unlock()
		deadline := time.Now().Add(within)
		for {
			mu.Lock()
			c, p := count, problems
			mu.Unlock()
			if len(p) > 0 {
				t.Fatalf("bad frames: %v", p)
			}
			if c >= target {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("only %d of %d new frames within %v (stats %+v, err %v)", c-(target-n), n, within, s.Stats(), s.Err())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFor(10, 15*time.Second)
	if r := s.Stats().Rate; r < 2 || r > 8 {
		t.Errorf("measured rate %.2f frames a second, expected about 5", r)
	}
	mu.Lock()
	before := last
	mu.Unlock()

	stop() // the camera goes away
	time.Sleep(1500 * time.Millisecond)
	publish(t, port, false) // and comes back
	waitFor(10, 40*time.Second)
	mu.Lock()
	after := last
	mu.Unlock()
	if after <= before+9 {
		t.Fatalf("index did not keep rising across the restart: %d then %d", before, after)
	}
	st := s.Stats()
	if st.Restarts < 1 {
		t.Fatalf("no restart counted: %+v", st)
	}
	t.Logf("stats after reconnect: %+v", st)
	if strings.Contains(st.LastError, "livepass") {
		t.Fatalf("password in the last error: %s", st.LastError)
	}
	if st.LastError == "" {
		t.Fatal("LastError empty although there was a restart")
	}
	s.Close()
	if s.Err() != nil {
		t.Fatalf("Err after Close: %v", s.Err())
	}
}

// ffprobeStreams returns the stream kinds and the duration of a media file.
func ffprobeFile(t *testing.T, path string) (kinds []string, dur float64) {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type:format=duration",
		"-of", "json", path).Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var p struct {
		Streams []struct {
			Type string `json:"codec_type"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Streams {
		kinds = append(kinds, s.Type)
	}
	dur, _ = strconv.ParseFloat(p.Format.Duration, 64)
	return kinds, dur
}

func TestRecordWritesPlayableFiles(t *testing.T) {
	port := mediamtx(t)
	publish(t, port, true)
	url := fmt.Sprintf("rtsp://cam:recpass@127.0.0.1:%d/test", port)
	dir := filepath.Join(t.TempDir(), "footage")
	start := time.Now()
	err := Record(context.Background(), RecordOptions{URL: url, Camera: "feeder 100%", Dir: dir,
		SegmentSeconds: 2, Duration: 6 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 6*time.Second+stopGrace {
		t.Fatalf("took %v", d)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "feeder_100_-*.mkv"))
	if len(files) < 2 {
		ents, _ := os.ReadDir(dir)
		t.Fatalf("want at least 2 segment files, got %v (dir: %v)", files, ents)
	}
	for _, f := range files {
		kinds, dur := ffprobeFile(t, f)
		hasV, hasA := false, false
		for _, k := range kinds {
			hasV = hasV || k == "video"
			hasA = hasA || k == "audio"
		}
		if !hasV || !hasA || dur <= 0.5 {
			t.Errorf("%s: streams %v duration %.2f, want video+audio and a real duration", f, kinds, dur)
		}
		t.Logf("%s: %v, %.2f s", filepath.Base(f), kinds, dur)
	}
}

// Cancelling the context finishes the last file properly.
func TestRecordStopsCleanlyOnCancel(t *testing.T) {
	port := mediamtx(t)
	publish(t, port, true)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	start := time.Now()
	err := Record(ctx, RecordOptions{URL: fmt.Sprintf("rtsp://127.0.0.1:%d/test", port), Camera: "c", Dir: dir})
	if err != nil {
		t.Fatalf("a stop by cancel is not an error: %v", err)
	}
	if d := time.Since(start); d > 4*time.Second+stopGrace {
		t.Fatalf("took %v", d)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "c-*.mkv"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	if _, dur := ffprobeFile(t, files[0]); dur < 2 {
		t.Fatalf("duration %.2f after a 4 s recording", dur)
	}
}

// What a hard kill (power cut, crash) leaves behind: documented by test. A
// Matroska file written by the segment muxer is still readable up to the last
// complete cluster.
func TestHardKilledRecordingStillPlayable(t *testing.T) {
	port := mediamtx(t)
	publish(t, port, false)
	dir := t.TempDir()
	o := RecordOptions{URL: fmt.Sprintf("rtsp://127.0.0.1:%d/test", port), Camera: "k", Dir: dir,
		SegmentSeconds: 600, Transport: "tcp"}
	cmd := exec.Command("ffmpeg", o.recordArgs()...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	cmd.Process.Kill()
	cmd.Wait()
	files, _ := filepath.Glob(filepath.Join(dir, "k-*.mkv"))
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	kinds, dur := ffprobeFile(t, files[0])
	t.Logf("after SIGKILL: streams %v, duration reported %.2f s", kinds, dur)
	if len(kinds) < 1 {
		t.Fatalf("killed recording lost its streams: %v", kinds)
	}
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", files[0], "-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("decoding the killed file failed: %v %s", err, out)
	}
	if len(bytes.TrimSpace(out)) > 0 {
		t.Errorf("decoding the killed file complained: %s", out)
	}
}
