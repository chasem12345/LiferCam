package live

// These tests need ffmpeg and a real RTSP server. They run only when
// LIFERCAM_MEDIAMTX names a MediaMTX binary; otherwise they say so and skip.
// The H.265 one also needs LIFERCAM_HEVC, a recording of a camera's H.265
// stream (it is only read).

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"lifercam/internal/config"
)

func rtspServer(t *testing.T) int {
	t.Helper()
	bin := os.Getenv("LIFERCAM_MEDIAMTX")
	if bin == "" {
		t.Skip("LIFERCAM_MEDIAMTX is not set: skipping the live test of the relay (it should name a MediaMTX binary)")
	}
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed", p)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	conf := filepath.Join(t.TempDir(), "mediamtx.yml")
	yml := fmt.Sprintf("logLevel: warn\nrtsp: yes\nrtspAddress: 127.0.0.1:%d\nrtspTransports: [tcp]\nrtmp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\napi: no\nmetrics: no\npprof: no\nplayback: no\npaths:\n  all_others:\n", port)
	if err := os.WriteFile(conf, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, conf)
	cmd.Dir = t.TempDir()
	if err := cmd.Start(); err != nil {
		t.Fatalf("could not start MediaMTX: %v", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 100*time.Millisecond)
		if err == nil {
			c.Close()
			return port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("MediaMTX did not start listening")
	return 0
}

// publish sends a stream to the server until the returned function is called or
// the test ends.
func publish(t *testing.T, url string, input ...string) (stop func()) {
	t.Helper()
	args := append(append([]string{"-v", "error", "-nostdin"}, input...), "-f", "rtsp", "-rtsp_transport", "tcp", url)
	cmd := exec.Command("ffmpeg", args...)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() && logs.Len() > 0 {
			t.Logf("the publisher said: %s", logs.String())
		}
	}
	t.Cleanup(stop)
	return stop
}

func testPicture(sound string) []string {
	return []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=15",
		"-re", "-f", "lavfi", "-i", "sine=frequency=600:sample_rate=16000",
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "15", "-pix_fmt", "yuv420p",
		"-c:a", sound, "-ac", "1"}
}

var mapLine = regexp.MustCompile(`URI="([^"]+)"`)

// relayed waits for the playlist, then reads the init segment and the newest
// media segment through the hub and counts their packets.
func relayed(t *testing.T, h *Hub, within time.Duration) (codecs, list string, packets map[string]int) {
	t.Helper()
	start := time.Now()
	var data []byte
	for {
		var err error
		if data, _, err = h.Playlist(context.Background(), "cam", false); err == nil {
			break
		}
		if time.Since(start) > within {
			t.Fatalf("no playlist within %s: %v", within, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	list = string(data)
	read := func(name string) []byte {
		f, err := h.Open("cam", false, name)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, list)
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		return b
	}
	init := read(mapLine.FindStringSubmatch(list)[1])
	lines := strings.Fields(list)
	// Every file is named by name alone, never by a folder or an address.
	for _, line := range lines {
		if m := mapLine.FindStringSubmatch(line); (m != nil && strings.Contains(m[1], "/")) || (!strings.HasPrefix(line, "#") && strings.Contains(line, "/")) {
			t.Fatalf("the playlist names a file by more than its name: %s", line)
		}
	}
	segment := read(lines[len(lines)-1])
	both := filepath.Join(t.TempDir(), "both.mp4")
	if err := os.WriteFile(both, append(init, segment...), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-count_packets",
		"-show_entries", "stream=codec_name,codec_tag_string,nb_read_packets", "-of", "compact=p=0", both).Output()
	if err != nil {
		t.Fatal(err)
	}
	packets = map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := map[string]string{}
		for _, kv := range strings.Split(line, "|") {
			k, v, _ := strings.Cut(kv, "=")
			f[k] = v
		}
		n, _ := strconv.Atoi(f["nb_read_packets"])
		packets[f["codec_name"]+"/"+f["codec_tag_string"]] = n
	}
	t.Logf("first playlist after %s, %d KB segment, packets %v", time.Since(start).Round(100*time.Millisecond), len(segment)/1024, packets)
	return Codecs(init), list, packets
}

func liveHub(t *testing.T, url string) (*Hub, string) {
	t.Helper()
	dir := t.TempDir()
	h := New(Options{Dir: dir, Idle: 3 * time.Second, BackoffMin: 300 * time.Millisecond, BackoffMax: time.Second,
		Cameras: func() []config.Camera { return []config.Camera{{Name: "cam", URL: url}} },
		Log:     slog.New(slog.NewTextHandler(os.Stderr, nil))})
	t.Cleanup(h.Close)
	return h, dir
}

func stopsAndEmpties(t *testing.T, h *Hub, dir string) {
	t.Helper()
	asked := time.Now()
	for {
		h.mu.Lock()
		n := len(h.relays)
		h.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Since(asked) > 10*time.Second {
			t.Fatal("the relay did not stop")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if left := filesIn(dir); len(left) != 0 {
		t.Errorf("left in the folder: %v", left)
	}
	t.Logf("stopped and emptied %s after the last request", time.Since(asked).Round(100*time.Millisecond))
}

func TestARelayCarriesH264WithItsSoundAndSurvivesARestartOfTheCamera(t *testing.T) {
	port := rtspServer(t)
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/h264", port)
	stop := publish(t, url, testPicture("aac")...)
	h, dir := liveHub(t, url)
	codecs, list, packets := relayed(t, h, 20*time.Second)
	if !strings.HasPrefix(codecs, "avc1.") || !strings.HasSuffix(codecs, ",mp4a.40.2") {
		t.Errorf("codecs %q", codecs)
	}
	if packets["h264/avc1"] == 0 || packets["aac/mp4a"] == 0 {
		t.Errorf("a segment lacks picture or sound: %v", packets)
	}
	before := mapLine.FindString(list)

	stop()
	time.Sleep(1500 * time.Millisecond)
	publish(t, url, testPicture("aac")...)
	back := time.Now()
	for {
		data, _, err := h.Playlist(context.Background(), "cam", false)
		if err == nil && mapLine.FindString(string(data)) != before {
			break
		}
		if time.Since(back) > 20*time.Second {
			t.Fatalf("no new playlist after the camera came back: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("a new playlist %s after the camera was back", time.Since(back).Round(100*time.Millisecond))
	if _, _, packets := relayed(t, h, 10*time.Second); packets["h264/avc1"] == 0 || packets["aac/mp4a"] == 0 {
		t.Errorf("after the restart: %v", packets)
	}
	stopsAndEmpties(t, h, dir)
}

func TestARelayLeavesOutSoundNoBrowserPlays(t *testing.T) {
	port := rtspServer(t)
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/g711", port)
	publish(t, url, testPicture("pcm_mulaw")...)
	h, _ := liveHub(t, url)
	codecs, _, packets := relayed(t, h, 20*time.Second)
	if strings.Contains(codecs, ",") || packets["h264/avc1"] == 0 || len(packets) != 1 {
		t.Errorf("codecs %q, packets %v", codecs, packets)
	}
}

func TestARelayCopiesTheCamerasH265AsHvc1(t *testing.T) {
	port := rtspServer(t)
	file := os.Getenv("LIFERCAM_HEVC")
	if file == "" {
		t.Skip("LIFERCAM_HEVC is not set: it should name a recording of a camera's H.265 stream")
	}
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/hevc", port)
	// The picture is copied; the recordings' own sound track is empty, so a
	// tone takes its place.
	publish(t, url, "-re", "-stream_loop", "-1", "-i", file,
		"-re", "-f", "lavfi", "-i", "sine=frequency=600:sample_rate=16000",
		"-map", "0:v:0", "-map", "1:a:0", "-c:v", "copy", "-c:a", "aac", "-ac", "1")
	h, dir := liveHub(t, url)
	codecs, _, packets := relayed(t, h, 30*time.Second)
	if !strings.HasPrefix(codecs, "hvc1.") || !strings.HasSuffix(codecs, ",mp4a.40.2") {
		t.Errorf("codecs %q", codecs)
	}
	if packets["hevc/hvc1"] == 0 || packets["aac/mp4a"] == 0 {
		t.Errorf("a segment lacks picture or sound: %v", packets)
	}
	t.Logf("codecs %s", codecs)
	stopsAndEmpties(t, h, dir)
}
