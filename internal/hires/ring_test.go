package hires

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestHideTakesTheAddressAndPasswordOut(t *testing.T) {
	url := "rtsp://admin:s3cret@10.0.0.9/large"
	got := hide("could not open rtsp://admin:s3cret@10.0.0.9/large: bad password s3cret", url)
	if strings.Contains(got, "s3cret") || strings.Contains(got, "10.0.0.9") {
		t.Fatalf("the text still gives the camera away: %q", got)
	}
	if got := hide("Connection to tcp://10.0.0.9:554?timeout=0 failed", url); strings.Contains(got, "10.0.0.9") {
		t.Fatalf("the camera's host by itself is still there: %q", got)
	}
	if got := hide("plain text", ""); got != "plain text" {
		t.Fatalf("with no address the text must be left alone, got %q", got)
	}
}

func TestOpenRingNeedsAnAddressAndAFolder(t *testing.T) {
	if _, err := OpenRing(context.Background(), RingOptions{Dir: t.TempDir()}); err == nil {
		t.Error("no address must be an error")
	}
	if _, err := OpenRing(context.Background(), RingOptions{URL: "rtsp://127.0.0.1:1/x"}); err == nil {
		t.Error("no folder must be an error")
	}
}

func TestRingReadsTheListAndDropsOldFiles(t *testing.T) {
	dir := t.TempDir()
	r := &Ring{o: RingOptions{Dir: dir, Keep: 5 * time.Second}}
	r.o.Options = r.o.Options.fixed()
	r.w, r.h = 1280, 720 // sized already: no ffprobe needed
	list := filepath.Join(dir, "list-0000.csv")
	touch := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var lines string
	for i := 0; i < 5; i++ {
		touch(fmt.Sprintf("seg-0000-%06d.mkv", i))
	}
	// The first file of a session starts at 0: it is thrown away.
	lines += "seg-0000-000000.mkv,0.000000,1798140089.706000\n"
	lines += "seg-0000-000001.mkv,1798140089.669000,1798140091.686000\n"
	lines += "seg-0000-000002.mkv,1798140091.651000,1798140093.666000\n"
	// A line still being written is left for the next read.
	if err := os.WriteFile(list, []byte(lines+"seg-0000-000003.mkv,17981400"), 0o644); err != nil {
		t.Fatal(err)
	}
	var offset int64
	r.readList(context.Background(), list, &offset)
	if len(r.segs) != 2 || r.segs[0].start != 1798140089.669 || filepath.Base(r.segs[1].path) != "seg-0000-000002.mkv" {
		t.Fatalf("after the first read the ring holds %+v", r.segs)
	}
	if _, err := os.Stat(filepath.Join(dir, "seg-0000-000000.mkv")); err == nil {
		t.Error("the session's first file, with no clock in it, was kept")
	}
	// The rest of the line arrives, and one more: the files more than Keep
	// behind the newest are removed.
	lines += "seg-0000-000003.mkv,1798140093.639000,1798140095.680000\n"
	lines += "seg-0000-000004.mkv,1798140095.648000,1798140097.653000\n"
	if err := os.WriteFile(list, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	r.readList(context.Background(), list, &offset)
	if len(r.segs) != 3 || filepath.Base(r.segs[0].path) != "seg-0000-000002.mkv" {
		t.Fatalf("after the second read the ring holds %+v", r.segs)
	}
	if _, err := os.Stat(filepath.Join(dir, "seg-0000-000001.mkv")); err == nil {
		t.Error("a file older than Keep was not removed")
	}
	if got := r.between(1798140094, 1798140096); len(got) != 2 {
		t.Errorf("between found %d files, want the two that hold that stretch", len(got))
	}
	r.readList(context.Background(), list, &offset) // nothing new
	if len(r.segs) != 3 {
		t.Errorf("a read with nothing new changed the ring: %+v", r.segs)
	}
}

// The test below needs a real RTSP server. It runs only when LIFERCAM_MEDIAMTX
// names a MediaMTX binary; otherwise it says so and skips.
func rtspServer(t *testing.T) int {
	t.Helper()
	need(t)
	bin := os.Getenv("LIFERCAM_MEDIAMTX")
	if bin == "" {
		t.Skip("LIFERCAM_MEDIAMTX is not set: skipping the live test of the ring (it should name a MediaMTX binary)")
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
	var logs bytes.Buffer
	cmd := exec.Command(bin, conf)
	cmd.Dir = t.TempDir()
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

// run starts a program that is killed when the test ends.
func run(t *testing.T, stdout io.Writer, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	cmd.Stdout = stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() && logs.Len() > 0 {
			t.Logf("%s said:\n%s", name, logs.String())
		}
	})
	return cmd
}

// whiteBox is the box around the white pixels of a frame, and whether there
// are enough of them to be the test's square.
func whiteBox(f *core.Frame) (core.Box, bool) {
	x0, y0, x1, y1, n := f.W, f.H, -1, -1, 0
	for y := 0; y < f.H; y++ {
		for x := 0; x < f.W; x++ {
			p := f.RGB[(y*f.W+x)*3:]
			if p[0] > 225 && p[1] > 225 && p[2] > 225 {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
				n++
			}
		}
	}
	return core.Box{float64(x0), float64(y0), float64(x1 + 1), float64(y1 + 1)}, n > 400
}

func TestRingTakesABirdsPictureFromTheLiveLargeStream(t *testing.T) {
	port := rtspServer(t)
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/large", port)
	// A 1280x720 stream, a key frame every second, with a white square going
	// left to right (140 pixels a second) and a grey one going down.
	run(t, nil, "ffmpeg", "-v", "error", "-nostdin",
		"-re", "-f", "lavfi", "-i", "color=c=0x303030:size=1280x720:rate=25",
		"-re", "-f", "lavfi", "-i", "color=c=white:size=120x120:rate=25",
		"-re", "-f", "lavfi", "-i", "color=c=0xc0c0c0:size=90x90:rate=25",
		"-filter_complex", "[0][1]overlay=x='mod(40+t*140,1100)':y=200[a];[a][2]overlay=x=600:y='mod(20+t*70,600)'",
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p",
		"-f", "rtsp", "-rtsp_transport", "tcp", url)

	ctx := context.Background()
	dir := t.TempDir()
	ring, err := OpenRing(ctx, RingOptions{URL: url, Dir: dir, BackoffMin: 300 * time.Millisecond, BackoffMax: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer ring.Close()
	// The ring starts before the publisher is up: it must keep trying.
	deadline := time.Now().Add(30 * time.Second)
	for {
		ring.mu.Lock()
		n := len(ring.segs)
		ring.mu.Unlock()
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			_, restarts, last := ring.Stats()
			t.Fatalf("the ring holds %d files after 30 s (%d restarts, last error %q)", n, restarts, last)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The watched stream: the same camera, small, 5 frames a second, each
	// frame stamped when it is read, as capture does.
	pr, pw := io.Pipe()
	run(t, pw, "ffmpeg", "-v", "error", "-nostdin", "-rtsp_transport", "tcp", "-i", url,
		"-vf", "fps=5,scale=320:180:flags=area", "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1")
	var mu sync.Mutex
	var frames []*core.Frame
	go func() {
		const n = 320 * 180 * 3
		for i := 0; ; i++ {
			buf := make([]byte, n)
			if _, err := io.ReadFull(pr, buf); err != nil {
				return
			}
			f := &core.Frame{Camera: "cam", Index: int64(i), Time: time.Now(), W: 320, H: 180, RGB: buf}
			ring.Watch(f)
			mu.Lock()
			frames = append(frames, f)
			mu.Unlock()
		}
	}()
	deadline = time.Now().Add(40 * time.Second)
	for {
		mu.Lock()
		n := len(frames)
		mu.Unlock()
		if n >= 70 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d watched frames after 40 s", n)
		}
		time.Sleep(100 * time.Millisecond)
	}
	mu.Lock()
	seen := append([]*core.Frame(nil), frames...)
	mu.Unlock()

	// The "bird" is the white square as the watched stream showed it two to
	// three seconds ago.
	var shot core.Shot
	found := false
	for k := len(seen) - 15; k < len(seen)-10 && !found; k++ {
		if box, ok := whiteBox(seen[k]); ok {
			shot = core.Shot{Time: seen[k].Time, Box: box, FrameW: 320, FrameH: 180, Score: 0.5}
			found = true
		}
	}
	if !found {
		t.Fatal("the white square was not in the watched frames")
	}
	tr := core.Track{ID: 1, Start: seen[len(seen)-40].Time, End: seen[len(seen)-1].Time, Shots: []core.Shot{shot}}
	if n := ring.Improve(ctx, &tr); n != 1 {
		st, restarts, last := ring.Stats()
		t.Fatalf("Improve swapped %d pictures, want 1 (stats %+v, %d restarts, last error %q)", n, st, restarts, last)
	}
	gap, known := ring.Gap()
	if !known || gap < -2500*time.Millisecond || gap > 500*time.Millisecond {
		t.Errorf("the gap is %v (known %v); the watched frames are stamped late, so it should be a little below zero", gap, known)
	}
	t.Logf("gap %v", gap)
	s := tr.Shots[0]
	if s.FrameW != 1280 || s.FrameH != 720 || s.Crop == nil {
		t.Fatalf("the shot was not swapped for one from the large stream: frame %dx%d", s.FrameW, s.FrameH)
	}
	if side := s.Crop.Bounds().Dx(); side < 130 || side > 170 {
		t.Errorf("the new picture is %d wide, want about 150 (the 120 pixel square and its margin)", side)
	}
	// The square moves 140 pixels a second: its middle is still white if the
	// frame taken is within a third of a second of the right one.
	if c := s.Crop.RGBAAt(s.Crop.Bounds().Dx()/2, s.Crop.Bounds().Dy()/2); c.R < 200 || c.G < 200 {
		t.Errorf("the middle of the new picture should be the white square, got %v", c)
	}
	if st, _, _ := ring.Stats(); st.Better != 1 || st.Gaps != 1 {
		t.Errorf("stats %+v, want 1 better picture and 1 measured gap", st)
	}

	ring.Close()
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 0 {
		t.Errorf("Close left %d files in the ring's folder", len(left))
	}
}

func TestRingHandsAMomentAtAFilesEndToTheNextFile(t *testing.T) {
	path := largeClip(t) // 8 s; stands in for two ring files that follow each other
	r := &Ring{o: RingOptions{Wait: 100 * time.Millisecond}}
	r.o.Options = r.o.Options.fixed()
	r.w, r.h = 1280, 720
	r.known, r.gap = true, 0
	const base = 1798140000.0
	// The first "file" claims to end at 60 s, far past the clip's 8 s: a pull
	// from it at 59.95 s would find no frame.
	r.segs = []segment{{path: path, start: base, end: base + 60}, {path: path, start: base + 59.98, end: base + 68}}
	shot := core.Shot{Time: time.Unix(0, int64((base+59.95)*1e9)), Box: core.Box{10, 50, 40, 80}, FrameW: 320, FrameH: 180}
	if ok, _ := r.improve(context.Background(), &shot); !ok || shot.FrameW != 1280 {
		t.Fatalf("a moment in the last instant of a file was not taken from the next file (ok %v, frame %d wide)", ok, shot.FrameW)
	}
	// A moment older than everything kept is left alone.
	old := core.Shot{Time: time.Unix(0, int64((base-30)*1e9)), Box: core.Box{10, 50, 40, 80}, FrameW: 320, FrameH: 180}
	if ok, _ := r.improve(context.Background(), &old); ok {
		t.Fatal("a moment older than the ring was swapped")
	}
	// So is one the stream never reaches.
	late := core.Shot{Time: time.Unix(0, int64((base+500)*1e9)), Box: core.Box{10, 50, 40, 80}, FrameW: 320, FrameH: 180}
	if ok, _ := r.improve(context.Background(), &late); ok {
		t.Fatal("a moment the ring never reached was swapped")
	}
}

func TestHideTakesOutThePasswordHoweverItIsWritten(t *testing.T) {
	url := "rtsp://watcher:pa%40ss-word@10.0.0.9/large?password=in-the-query"
	for _, text := range []string{
		"watcher was refused with pa@ss-word",
		"watcher was refused with pa%40ss-word",
		"method DESCRIBE failed for rtsp://10.0.0.9:554/large?password=in-the-query/trackID=1",
	} {
		got := hide(text, url)
		for _, bad := range []string{"pa@ss-word", "pa%40ss-word", "watcher", "in-the-query", "10.0.0.9"} {
			if strings.Contains(got, bad) {
				t.Errorf("%q still holds %q: %q", text, bad, got)
			}
		}
	}
}
