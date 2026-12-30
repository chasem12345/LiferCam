package clip_test

import (
	"context"
	"fmt"
	"image"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/box"
	"lifercam/internal/capture"
	"lifercam/internal/clip"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/hires"
	"lifercam/internal/pipeline"
	"lifercam/internal/store"
)

// This test needs a real RTSP server. It runs only when LIFERCAM_MEDIAMTX names
// a MediaMTX binary; otherwise it says so and skips. It loads no bird model.
func server(t *testing.T) int {
	t.Helper()
	bin := os.Getenv("LIFERCAM_MEDIAMTX")
	if bin == "" {
		t.Skip("LIFERCAM_MEDIAMTX is not set: skipping the live test of clips (it should name a MediaMTX binary)")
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

// visitor finds a "bird" in every frame while it is there.
type visitor struct{ there atomic.Bool }

func (v *visitor) Find(context.Context, []byte, float64) ([]core.Detection, error) {
	if !v.there.Load() {
		return nil, nil
	}
	return []core.Detection{{Box: core.Box{100, 60, 180, 140}, Score: 0.9}}, nil
}

type robin struct{}

func (robin) Name(context.Context, []*image.RGBA) ([]core.Candidate, error) {
	return []core.Candidate{{ID: "robin", P: 0.95}}, nil
}

type sink struct{ st *store.Store }

func (s sink) Track(tr core.Track, note string) error {
	return s.st.SaveTrack("20261225-120000-live", tr, note)
}
func (s sink) Visit(v core.Visit, closed bool) error {
	return s.st.SaveVisit("20261225-120000-live", v, closed)
}

func TestALiveVisitGetsAClip(t *testing.T) {
	port := server(t)
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/cam", port)
	// The sound is Opus: MediaMTX passes this ffmpeg's Opus on, where the AAC
	// it publishes arrives empty.
	pub := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-re", "-f", "lavfi", "-i",
		"testsrc2=size=640x360:rate=25[out0];sine=frequency=440:sample_rate=48000[out1]",
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p",
		"-c:a", "libopus", "-f", "rtsp", "-rtsp_transport", "tcp", url)
	if err := pub.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pub.Process.Kill(); pub.Wait() })
	time.Sleep(2 * time.Second)

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const run = "20261225-120000-live"
	if err := st.BeginRun(store.Run{ID: run, Started: time.Now(), Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	var on atomic.Bool
	on.Store(true)
	bird := &visitor{}
	ringDir := t.TempDir()
	log := slog.Default()
	b := box.New(box.Deps{
		Open: func(ctx context.Context, cam config.Camera) (box.Frames, error) {
			return capture.Open(ctx, capture.Options{Camera: cam.Name, URL: cam.URL, FPS: cam.FPS})
		},
		OpenLarge: func(ctx context.Context, cam config.Camera) (box.Large, error) {
			return hires.OpenRing(ctx, hires.RingOptions{URL: cam.LargeURL, Dir: ringDir, Sound: on.Load,
				BackoffMin: 300 * time.Millisecond, BackoffMax: time.Second})
		},
		Clips: func(cam config.Camera, large box.Large) box.Clips {
			return clip.Start(clip.Options{Cut: large.(*hires.Ring).Cut, On: on.Load, Log: log,
				Save: func(v core.Visit, path string) error {
					_, err := st.SaveClip(run, v.ID, path)
					return err
				}})
		},
		Options: func(config.Camera) (pipeline.Options, error) {
			po := pipeline.Options{AlwaysFind: true, FirstMin: -1}
			po.Visit.Gap = 3 * time.Second
			po.Visit.MinHits, po.Visit.AbsorbUnknown = 2, true
			return po, nil
		},
		Finder: bird, Namer: robin{}, Sink: sink{st},
	})
	defer b.Close()
	b.Apply([]config.Camera{{Name: "feeder", URL: url, LargeURL: url, FPS: 5}})

	wait := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(40 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("gave up waiting until %s", what)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	wait("the camera is watched", func() bool { h := b.Health(); return len(h) == 1 && h[0].State == box.Watching })
	time.Sleep(6 * time.Second) // so the ring holds what comes before the visit
	bird.there.Store(true)
	time.Sleep(4 * time.Second)
	bird.there.Store(false)

	var file string
	var lasted time.Duration
	wait("the visit has its clip", func() bool {
		visits, err := st.Visits(run, time.Now().Add(-time.Hour), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(visits) == 1 {
			file, lasted = visits[0].ClipFile, visits[0].End.Sub(visits[0].Start)
		}
		return file != ""
	})
	path := filepath.Join(st.MediaDir(), filepath.FromSlash(file))
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name:format=duration", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(out))
	if len(f) != 3 || f[0] != "h264" || f[1] != "opus" {
		t.Fatalf("the clip holds %q", f)
	}
	// The visit and 3 s on each side, from the key frame at or before.
	d, _ := strconv.ParseFloat(f[2], 64)
	if asked := lasted.Seconds() + 6; d < asked-1 || d > asked+4 {
		t.Errorf("the clip is %.1f s long for a visit of %v", d, lasted)
	}
	t.Logf("visit %v, clip %s: %v", lasted, file, f)

	// Turning clips off starts the large stream's copy again without sound; the
	// camera itself is left alone.
	restarts := b.Health()[0].Restarts
	on.Store(false)
	// The new copy is a new session: its files are numbered seg-0001-.
	done := filepath.Join(ringDir, "seg-0001-000001.mkv") // finished once the next one is there
	wait("the copy started again", func() bool {
		_, err := os.Stat(filepath.Join(ringDir, "seg-0001-000002.mkv"))
		return err == nil
	})
	kinds, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", done).Output()
	if err != nil || strings.Contains(string(kinds), "audio") {
		t.Errorf("with clips off the new file holds %q (%v)", kinds, err)
	}
	if h := b.Health()[0]; h.State != box.Watching || h.Restarts != restarts {
		t.Errorf("the camera was disturbed: %+v", h)
	}
}
