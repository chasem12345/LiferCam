package capture

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
)

// need skips the test when ffmpeg or ffprobe is not installed.
func need(t *testing.T) {
	t.Helper()
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed: skipping the capture tests that need it", p)
		}
	}
}

// clip makes a 4 second test recording from an ffmpeg lavfi source.
func clip(t *testing.T, name, lavfi string) string {
	t.Helper()
	need(t)
	path := filepath.Join(t.TempDir(), name+".mkv")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", lavfi,
		"-t", "4", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", path).CombinedOutput()
	if err != nil {
		t.Fatalf("could not make the test clip: %v: %s", err, out)
	}
	return path
}

func testsrc(size string) string { return "testsrc2=size=" + size + ":rate=25" }

// boxClip is a black clip with a white rectangle at x, y, w, h (camera pixels).
func boxClip(t *testing.T, name, size string, x, y, w, h int) string {
	return clip(t, name, fmt.Sprintf("color=c=black:size=%s:rate=25,drawbox=x=%d:y=%d:w=%d:h=%d:color=white:t=fill", size, x, y, w, h))
}

// readAll replays a file and returns copies of every frame (released).
func readAll(t *testing.T, o Options) ([]core.Frame, *Source) {
	t.Helper()
	s, err := Open(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out []core.Frame
	for f := range s.Frames() {
		c := *f
		c.RGB = append([]byte(nil), f.RGB...)
		c.Det = append([]byte(nil), f.Det...)
		c.More = append([]core.View(nil), f.More...)
		for i := range c.More {
			c.More[i].Det = append([]byte(nil), c.More[i].Det...)
		}
		out = append(out, c)
		f.Release()
	}
	if err := s.Err(); err != nil {
		t.Fatalf("replay ended with an error: %v", err)
	}
	return out, s
}

func TestFramesAtFiveFPS(t *testing.T) {
	path := clip(t, "hd", testsrc("1280x720"))
	start := time.Date(2026, 12, 1, 8, 0, 0, 123456789, time.UTC)
	frames, s := readAll(t, Options{Camera: "feeder", File: path, FPS: 5, Start: start})
	if len(frames) != 20 {
		t.Fatalf("want 20 frames (4 s at 5 a second), got %d", len(frames))
	}
	for i, f := range frames {
		if f.Camera != "feeder" || f.Index != int64(i) || f.W != 1280 || f.H != 720 {
			t.Fatalf("frame %d: camera %q index %d size %dx%d", i, f.Camera, f.Index, f.W, f.H)
		}
		if len(f.RGB) != 1280*720*3 || len(f.Det) != core.DetSize*core.DetSize*3 {
			t.Fatalf("frame %d: buffer sizes %d and %d", i, len(f.RGB), len(f.Det))
		}
		if want := start.Add(time.Duration(i) * 200 * time.Millisecond); !f.Time.Equal(want) {
			t.Fatalf("frame %d: time %v, want %v", i, f.Time, want)
		}
		if f.Scale != 0.5 {
			t.Fatalf("frame %d: scale %v, want 0.5", i, f.Scale)
		}
	}
	if st := s.Stats(); st.Delivered != 20 || st.Dropped != 0 {
		t.Fatalf("stats %+v", st)
	}
}

func TestDefaultStartIsFileTime(t *testing.T) {
	path := clip(t, "hd", testsrc("320x240"))
	mod := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	frames, _ := readAll(t, Options{File: path})
	if !frames[0].Time.Equal(mod) {
		t.Fatalf("frame 0 time %v, want the file's time %v", frames[0].Time, mod)
	}
}

func TestMaxWidth(t *testing.T) {
	path := clip(t, "hd", testsrc("1280x720"))
	frames, s := readAll(t, Options{File: path, MaxWidth: 853})
	f := frames[0]
	// 853 is made even (852); 720*852/1280 = 479.25, made even: 478.
	if f.W != 852 || f.H != 478 || len(f.RGB) != 852*478*3 {
		t.Fatalf("shrunk frame is %dx%d (%d bytes)", f.W, f.H, len(f.RGB))
	}
	if w, h := s.Size(); w != 852 || h != 478 {
		t.Fatalf("Size() = %dx%d", w, h)
	}
	if want := 640.0 / 852; math.Abs(f.Scale-want) > 1e-12 {
		t.Fatalf("scale %v, want %v", f.Scale, want)
	}
}

// bbox finds the box of bright pixels (grey above 128) in a picture of
// stride w pixels; ok is false when there are none.
func bbox(pix []byte, w, h int) (x0, y0, x1, y1 int, ok bool) {
	x0, y0, x1, y1 = w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * 3
			if pix[o] > 128 && pix[o+1] > 128 && pix[o+2] > 128 {
				x0, x1 = min(x0, x), max(x1, x)
				y0, y1 = min(y0, y), max(y1, y)
			}
		}
	}
	return x0, y0, x1 + 1, y1 + 1, x1 >= 0
}

// The letterbox rule for wide, tall and odd-sized cameras: size of the
// covered part, exact padding outside it, and a Scale that maps finder
// pixels back onto full-frame pixels.
func TestLetterboxAndScale(t *testing.T) {
	cases := []struct {
		name      string
		w, h      int
		bx, by    int // white rectangle in the camera picture
		bw, bh    int
		dw, dh    int // expected covered part of the finder picture
		wantScale float64
	}{
		{"wide", 1280, 720, 400, 100, 300, 200, 640, 360, 0.5},
		{"odd", 1000, 562, 100, 60, 320, 200, 640, 360, 0.64},
		{"tall", 720, 1280, 100, 300, 200, 400, 360, 640, 0.5},
		{"small", 320, 240, 40, 30, 80, 60, 640, 480, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := boxClip(t, c.name, fmt.Sprintf("%dx%d", c.w, c.h), c.bx, c.by, c.bw, c.bh)
			frames, _ := readAll(t, Options{File: path})
			if len(frames) != 20 {
				t.Fatalf("%d frames", len(frames))
			}
			f := frames[7]
			if f.W != c.w || f.H != c.h || math.Abs(f.Scale-c.wantScale) > 1e-12 {
				t.Fatalf("frame %dx%d scale %v", f.W, f.H, f.Scale)
			}
			// Padding: every byte outside the covered part is exactly 114.
			for _, fr := range frames {
				for y := 0; y < core.DetSize; y++ {
					for x := 0; x < core.DetSize; x++ {
						if x < c.dw && y < c.dh {
							continue
						}
						o := (y*core.DetSize + x) * 3
						if fr.Det[o] != 114 || fr.Det[o+1] != 114 || fr.Det[o+2] != 114 {
							t.Fatalf("frame %d: padding at (%d,%d) is %v, want 114 114 114", fr.Index, x, y, fr.Det[o:o+3])
						}
					}
				}
			}
			// Inside: the picture is black (0), not padding grey, along the
			// last covered row and column.
			for x := 0; x < c.dw; x++ {
				if o := ((c.dh-1)*core.DetSize + x) * 3; f.Det[o] > 40 {
					t.Fatalf("last covered row at x=%d is %d, should be picture not padding", x, f.Det[o])
				}
			}
			for y := 0; y < c.dh; y++ {
				if o := (y*core.DetSize + c.dw - 1) * 3; f.Det[o] > 40 {
					t.Fatalf("last covered column at y=%d is %d, should be picture not padding", y, f.Det[o])
				}
			}
			// The rectangle in the full picture is where the camera has it...
			x0, y0, x1, y1, ok := bbox(f.RGB, f.W, f.H)
			if !ok || abs(x0-c.bx) > 1 || abs(y0-c.by) > 1 || abs(x1-(c.bx+c.bw)) > 1 || abs(y1-(c.by+c.bh)) > 1 {
				t.Fatalf("full-frame box %d,%d,%d,%d, want %d,%d,%d,%d", x0, y0, x1, y1, c.bx, c.by, c.bx+c.bw, c.by+c.bh)
			}
			// ...and in the finder picture it is the same box times Scale.
			dx0, dy0, dx1, dy1, ok := bbox(f.Det, core.DetSize, core.DetSize)
			if !ok {
				t.Fatal("no bright box in the finder picture")
			}
			for i, pair := range [][2]float64{{float64(dx0) / f.Scale, float64(x0)}, {float64(dy0) / f.Scale, float64(y0)},
				{float64(dx1) / f.Scale, float64(x1)}, {float64(dy1) / f.Scale, float64(y1)}} {
				if math.Abs(pair[0]-pair[1]) > 1.0 {
					t.Fatalf("edge %d: finder box maps to %.2f full-frame px, the frame has it at %v", i, pair[0], pair[1])
				}
			}
		})
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// A pure red picture is (255,0,0) in RGB and (0,0,255) in Det.
func TestByteOrder(t *testing.T) {
	path := clip(t, "red", "color=c=red:size=640x480:rate=25")
	frames, _ := readAll(t, Options{File: path})
	f := frames[3]
	near := func(got byte, want int) bool { return abs(int(got)-want) <= 12 }
	for _, o := range []int{0, (240*640 + 320) * 3, (479*640 + 639) * 3} {
		if !near(f.RGB[o], 255) || !near(f.RGB[o+1], 0) || !near(f.RGB[o+2], 0) {
			t.Fatalf("RGB at %d is %v, want about 255 0 0", o, f.RGB[o:o+3])
		}
		if !near(f.Det[o], 0) || !near(f.Det[o+1], 0) || !near(f.Det[o+2], 255) {
			t.Fatalf("Det at %d is %v, want about 0 0 255", o, f.Det[o:o+3])
		}
	}
}

func TestDeterministicReplay(t *testing.T) {
	path := clip(t, "hd", testsrc("640x360"))
	start := time.Unix(1_700_000_000, 0)
	hash := func() string {
		frames, _ := readAll(t, Options{File: path, Start: start, Buffer: 2})
		h := sha256.New()
		for _, f := range frames {
			fmt.Fprint(h, f.Index, f.Time.UnixNano(), f.Scale)
			h.Write(f.RGB)
			h.Write(f.Det)
		}
		return fmt.Sprintf("%d:%x", len(frames), h.Sum(nil))
	}
	if a, b := hash(), hash(); a != b {
		t.Fatalf("two replays differ: %s vs %s", a, b)
	}
}

// Buffers are reused and never more than the bound are in use.
func TestReleaseAndBoundedBuffers(t *testing.T) {
	path := clip(t, "hd", testsrc("640x360"))
	s, err := Open(context.Background(), Options{File: path, FPS: 25, Buffer: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n := 0
	for f := range s.Frames() {
		n++
		if n == 10 {
			time.Sleep(200 * time.Millisecond) // let the pipeline fill up
		}
		f.Release()
		f.Release() // a second Release does nothing
	}
	if n != 100 {
		t.Fatalf("got %d frames, want 100", n)
	}
	bound := 3 + 5
	if s.fullPool.made > bound || s.detPool.made > bound {
		t.Fatalf("allocated %d and %d buffers, bound is %d", s.fullPool.made, s.detPool.made, bound)
	}
	if s.fullPool.made >= n/2 {
		t.Fatalf("buffers are not reused: %d allocated for %d frames", s.fullPool.made, n)
	}
}

// Frames that are never released hold buffers: the pipeline waits instead of
// growing.
func TestUnreleasedFramesStopTheReader(t *testing.T) {
	path := clip(t, "hd", testsrc("320x240"))
	s, err := Open(context.Background(), Options{File: path, FPS: 25, Buffer: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var held []*core.Frame
	for i := 0; i < 5; i++ {
		held = append(held, <-s.Frames())
	}
	time.Sleep(300 * time.Millisecond)
	if s.fullPool.made > 2+5 {
		t.Fatalf("allocated %d buffers while frames were held", s.fullPool.made)
	}
	for _, f := range held {
		f.Release()
	}
}

// processesWith lists the pids whose command line mentions text.
func processesWith(text string) []string {
	var pids []string
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err == nil && strings.Contains(string(b), text) && e.Name() != fmt.Sprint(os.Getpid()) {
			pids = append(pids, e.Name())
		}
	}
	return pids
}

func settleGoroutines(want int) int {
	var n int
	for i := 0; i < 50; i++ {
		n = runtime.NumGoroutine()
		if n <= want {
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
	return n
}

func TestCloseMidStreamLeavesNothing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("looks for the ffmpeg process in /proc")
	}
	path := clip(t, "hd", testsrc("1280x720"))
	before := runtime.NumGoroutine()
	s, err := Open(context.Background(), Options{File: path, FPS: 25, Buffer: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		(<-s.Frames()).Release()
	}
	if len(processesWith(path)) == 0 {
		t.Fatal("expected an ffmpeg process while streaming")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	if p := processesWith(path); len(p) != 0 {
		t.Fatalf("ffmpeg still running after Close: %v", p)
	}
	if after := settleGoroutines(before); after > before {
		buf := make([]byte, 1<<16)
		t.Fatalf("goroutines: %d before, %d after\n%s", before, after, buf[:runtime.Stack(buf, true)])
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err after Close: %v", err)
	}
	if _, ok := <-s.Frames(); ok {
		// Drained by Close, so the channel is closed and empty.
		t.Fatal("channel should be closed and empty")
	}
}

func TestContextCancelDoesTheSame(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("looks for the ffmpeg process in /proc")
	}
	path := clip(t, "hd", testsrc("1280x720"))
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	s, err := Open(ctx, Options{File: path, FPS: 25, Buffer: 2})
	if err != nil {
		t.Fatal(err)
	}
	(<-s.Frames()).Release()
	cancel()
	deadline := time.After(5 * time.Second)
	for open := true; open; {
		select {
		case f, ok := <-s.Frames():
			open = ok
			f.Release()
		case <-deadline:
			t.Fatal("channel did not close after the context was cancelled")
		}
	}
	if p := processesWith(path); len(p) != 0 {
		t.Fatalf("ffmpeg still running: %v", p)
	}
	s.Close()
	if after := settleGoroutines(before); after > before {
		t.Fatalf("goroutines: %d before, %d after", before, after)
	}
}

func TestMissingFile(t *testing.T) {
	need(t)
	start := time.Now()
	_, err := Open(context.Background(), Options{File: filepath.Join(t.TempDir(), "nope.mkv")})
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("want a quick error, got %v after %v", err, time.Since(start))
	}
	if !strings.Contains(err.Error(), "nope.mkv") {
		t.Fatalf("error should name the file: %v", err)
	}
	// A file that is not video.
	junk := filepath.Join(t.TempDir(), "junk.mkv")
	os.WriteFile(junk, []byte("not a video"), 0o644)
	if _, err := Open(context.Background(), Options{File: junk}); err == nil {
		t.Fatal("junk file accepted")
	}
	if _, err := Open(context.Background(), Options{}); err == nil {
		t.Fatal("no input accepted")
	}
	if _, err := Open(context.Background(), Options{File: "a", URL: "rtsp://h/x"}); err == nil {
		t.Fatal("both inputs accepted")
	}
}

const secretURL = "rtsp://watcher:hunter2pass@127.0.0.1:1/x"

func TestUnreachableCameraNoPassword(t *testing.T) {
	need(t)
	start := time.Now()
	_, err := Open(context.Background(), Options{Camera: "feeder", URL: secretURL})
	if err == nil {
		t.Fatal("expected an error")
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("took %v", d)
	}
	msg := err.Error()
	if strings.Contains(msg, "hunter2pass") {
		t.Fatalf("password in error text: %s", msg)
	}
	if !strings.Contains(msg, "could not reach the camera") || !strings.Contains(msg, "rtsp://watcher:***@127.0.0.1:1/x") {
		t.Fatalf("error should say what failed and show the redacted URL: %s", msg)
	}
}

// Slow consumer on a Realtime replay: the oldest waiting frames are dropped.
func TestDropOldest(t *testing.T) {
	path := clip(t, "hd", testsrc("640x360"))
	s, err := Open(context.Background(), Options{File: path, FPS: 25, Realtime: true, Buffer: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var idx []int64
	for f := range s.Frames() {
		idx = append(idx, f.Index)
		f.Release()
		time.Sleep(400 * time.Millisecond)
	}
	st := s.Stats()
	if st.Dropped == 0 {
		t.Fatalf("expected drops, stats %+v", st)
	}
	gaps := 0
	for i := 1; i < len(idx); i++ {
		if idx[i] <= idx[i-1] {
			t.Fatalf("indices not rising: %v", idx)
		}
		if idx[i] != idx[i-1]+1 {
			gaps++
		}
	}
	if gaps == 0 {
		t.Fatalf("no gaps in %v although %d were dropped", idx, st.Dropped)
	}
	if int64(len(idx))+st.Dropped != st.Delivered {
		t.Fatalf("read %d + dropped %d != delivered %d", len(idx), st.Dropped, st.Delivered)
	}
}

// Realtime replay with a quick consumer plays at the recording's speed.
func TestRealtimeSpeed(t *testing.T) {
	path := clip(t, "hd", testsrc("320x240"))
	start := time.Now()
	frames, _ := readAll(t, Options{File: path, Realtime: true})
	if d := time.Since(start); d < 2500*time.Millisecond {
		t.Fatalf("realtime replay of 4 s took only %v", d)
	}
	if len(frames) < 18 {
		t.Fatalf("only %d frames", len(frames))
	}
}

func TestRedact(t *testing.T) {
	cases := []struct{ in, want string }{
		{"rtsp://user:pw123@192.168.1.5:554/stream1", "rtsp://user:***@192.168.1.5:554/stream1"},
		{"rtsp://user:p%40ss@cam/x", "rtsp://user:***@cam/x"},
		{"rtsp://user@cam/x", "rtsp://user@cam/x"},
		{"rtsp://cam:554/x", "rtsp://cam:554/x"},
		{"/var/footage/a.mkv", "/var/footage/a.mkv"},
		{"", ""},
		// Does not parse: a space in the host, a bad port.
		{"rtsp://us er:secret@host name/x", "rtsp://***@host name/x"},
		{"rtsp://user:secret@host:notaport/x", "rtsp://***@host:notaport/x"},
		{"rtsp://user:pa@ss:word@host:99999x/x", "rtsp://***@host:99999x/x"},
		{"user:secret@host/x", "***@host/x"},
	}
	for _, c := range cases {
		got := Redact(c.in)
		if got != c.want {
			t.Errorf("Redact(%q) = %q, want %q", c.in, got, c.want)
		}
		if strings.Contains(got, "secret") || strings.Contains(got, "pw123") {
			t.Errorf("Redact(%q) leaks: %q", c.in, got)
		}
	}
}

func TestScrubFFmpegText(t *testing.T) {
	url := "rtsp://watcher:hunter2pass@10.0.0.9:554/Streaming/1"
	text := "[rtsp @ 0x55] method DESCRIBE failed: 401 Unauthorized\n" +
		"Error opening input file " + url + ".\n" +
		"retry with watcher:hunter2pass and rtsp://other:secret2@elsewhere/x too\n"
	got := scrub(text, url)
	for _, bad := range []string{"hunter2pass", "secret2"} {
		if strings.Contains(got, bad) {
			t.Fatalf("scrub left %q in: %s", bad, got)
		}
	}
	if !strings.Contains(got, "rtsp://watcher:***@10.0.0.9:554/Streaming/1") {
		t.Fatalf("scrub should keep the redacted URL: %s", got)
	}
	if !strings.Contains(got, "401 Unauthorized") {
		t.Fatalf("scrub removed the useful part: %s", got)
	}
}

// ffmpeg's real stderr, for an address it cannot reach, goes through scrub
// without the password surviving: this checks the whole chain including the
// tail buffer.
func TestFFmpegStderrScrubbed(t *testing.T) {
	need(t)
	o := Options{URL: secretURL, FFmpeg: "ffmpeg", Transport: "tcp", FPS: 5}
	cmd := exec.Command("ffmpeg", o.args(geometry(640, 360, 0), false)...)
	cmd.ExtraFiles = nil
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "hunter2pass") {
		t.Skip("this ffmpeg does not print the URL, nothing to scrub")
	}
	tb := &tailBuffer{max: 4096}
	tb.Write(out)
	if got := scrub(tb.String(), secretURL); strings.Contains(got, "hunter2pass") {
		t.Fatalf("password survived scrub: %s", got)
	}
}

func TestGeometry(t *testing.T) {
	g := geometry(1920, 1080, 0)
	if g.w != 1920 || g.h != 1080 || g.dw != 640 || g.dh != 360 || g.scale != 640.0/1920 {
		t.Fatalf("%+v", g)
	}
	g = geometry(3840, 2160, 1280)
	if g.w != 1280 || g.h != 720 || g.dw != 640 || g.dh != 360 || g.scale != 0.5 {
		t.Fatalf("%+v", g)
	}
	g = geometry(1280, 720, 4000) // wider than the camera: no change
	if g.w != 1280 {
		t.Fatalf("%+v", g)
	}
}

func TestFilterText(t *testing.T) {
	o := Options{URL: "rtsp://u:p@h/x", FPS: 5, Transport: "tcp", FFmpeg: "ffmpeg"}
	got := strings.Join(o.args(geometry(1920, 1080, 0), false), " ")
	for _, want := range []string{"-rtsp_transport tcp", "fps=5,scale=1920:1080:flags=area,split=2[full][d]",
		"[d]scale=640:360:flags=area,format=bgr24,pad=640:640:0:0:color=0x727272[det]",
		"-pix_fmt rgb24 pipe:3", "-pix_fmt bgr24 pipe:4", "-an", "-nostdin"} {
		if !strings.Contains(got, want) {
			t.Errorf("command line lacks %q:\n%s", want, got)
		}
	}
	o.HWAccel = "cuda"
	if got := strings.Join(o.args(geometry(1920, 1080, 0), false), " "); !strings.Contains(got, "-hwaccel cuda -rtsp_transport") {
		t.Errorf("hwaccel should come before the input: %s", got)
	}
}
