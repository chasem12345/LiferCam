package capture

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSink keeps what it is given.
type fakeSink struct {
	mu          sync.Mutex
	unwanted    bool
	got         bytes.Buffer
	runs, ended int
	none, alone int
}

func (s *fakeSink) Wanted() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.unwanted }
func (s *fakeSink) want(on bool) { s.mu.Lock(); defer s.mu.Unlock(); s.unwanted = !on }
func (s *fakeSink) NoSound()     { s.mu.Lock(); defer s.mu.Unlock(); s.none++ }
func (s *fakeSink) Alone()       { s.mu.Lock(); defer s.mu.Unlock(); s.alone++ }
func (s *fakeSink) Run() io.WriteCloser {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs++
	return s
}
func (s *fakeSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got.Write(p)
}
func (s *fakeSink) Close() error { s.mu.Lock(); defer s.mu.Unlock(); s.ended++; return nil }

func (s *fakeSink) figures() (bytes, runs, ended, none, alone int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got.Len(), s.runs, s.ended, s.none, s.alone
}

// recording makes a file of the given seconds of picture, with or without sound.
func recording(t *testing.T, seconds int, sound bool) string {
	t.Helper()
	need(t)
	path := filepath.Join(t.TempDir(), "r.mkv")
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=320x180:rate=10:duration=%d", seconds)}
	if sound {
		args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=2000:sample_rate=16000:duration=%d", seconds), "-c:a", "aac")
	}
	args = append(args, "-c:v", "mpeg4", path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return path
}

func count(t *testing.T, o Options) int {
	t.Helper()
	s, err := Open(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n := 0
	for f := range s.Frames() {
		n++
		f.Release()
	}
	if s.Err() != nil {
		t.Fatal(s.Err())
	}
	return n
}

func TestSoundIsAskedForOnlyWhenWantedAndTheMapIsOptional(t *testing.T) {
	o := Options{URL: "rtsp://10.0.0.9/sub", FPS: 5, Transport: "tcp"}
	g := geometry(640, 360, 0)
	without := strings.Join(o.args(g, false), " ")
	if strings.Contains(without, "pipe:5") || strings.Contains(without, "0:a") {
		t.Errorf("sound asked for when not wanted: %s", without)
	}
	with := strings.Join(o.args(g, true), " ")
	if !strings.HasPrefix(with, without) || !strings.HasSuffix(with, "-map 0:a:0? -vn -af aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono -f s16le -flush_packets 1 pipe:5") {
		t.Errorf("args with sound: %s", with)
	}
}

func TestPicturesAndSoundComeFromOneFFmpeg(t *testing.T) {
	path := recording(t, 4, true)
	for _, realtime := range []bool{false, true} {
		sink := &fakeSink{}
		started := time.Now()
		n := count(t, Options{File: path, FPS: 5, Realtime: realtime, Buffer: 64, Sound: sink})
		got, runs, ended, none, _ := sink.figures()
		t.Logf("realtime %v: %d frames, %d bytes of sound in %v", realtime, n, got, time.Since(started).Round(time.Millisecond))
		if n < 19 || n > 21 {
			t.Errorf("%d frames, want about 20", n)
		}
		// 4 s of 16-bit mono at 32 kHz, give or take what AAC pads.
		if got < 4*64000 || got > 4*64000+12800 || runs != 1 || ended != 1 || none != 0 {
			t.Errorf("%d bytes of sound, %d runs, %d ended, %d told of no sound", got, runs, ended, none)
		}
	}
}

func TestACameraWithoutSoundStillGivesFrames(t *testing.T) {
	sink := &fakeSink{}
	if n := count(t, Options{File: recording(t, 2, false), FPS: 5, Sound: sink}); n < 9 || n > 11 {
		t.Errorf("%d frames, want about 10", n)
	}
	if got, runs, _, none, _ := sink.figures(); got != 0 || runs != 0 || none != 1 {
		t.Errorf("%d bytes, %d runs, %d told of no sound", got, runs, none)
	}
}

func TestSoundNobodyWantsIsNotDecoded(t *testing.T) {
	sink := &fakeSink{unwanted: true}
	if n := count(t, Options{File: recording(t, 2, true), FPS: 5, Sound: sink}); n < 9 {
		t.Errorf("%d frames", n)
	}
	if got, runs, _, _, _ := sink.figures(); got != 0 || runs != 0 {
		t.Errorf("%d bytes, %d runs", got, runs)
	}
}

// ---- with the local server ----

func liveSource(t *testing.T, port int, sink SoundSink, ffmpeg string) (frames func() int, s *Source) {
	t.Helper()
	s, err := Open(context.Background(), Options{Camera: "live", URL: fmt.Sprintf("rtsp://127.0.0.1:%d/test", port), FPS: 5,
		Sound: sink, FFmpeg: ffmpeg, StallTimeout: 5 * time.Second, BackoffMin: 100 * time.Millisecond, BackoffMax: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	n := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for f := range s.Frames() {
			mu.Lock()
			n++
			mu.Unlock()
			f.Release()
		}
	}()
	t.Cleanup(func() { s.Close(); <-done })
	return func() int { mu.Lock(); defer mu.Unlock(); return n }, s
}

func until(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("it never came to be that " + what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestLiveSoundWantedLaterIsHeardAfterOneRestart(t *testing.T) {
	port := mediamtx(t)
	publish(t, port, true)
	sink := &fakeSink{unwanted: true}
	frames, s := liveSource(t, port, sink, "")
	until(t, "pictures come", 15*time.Second, func() bool { return frames() >= 5 })
	if got, runs, _, _, _ := sink.figures(); got != 0 || runs != 0 {
		t.Fatalf("sound before it was wanted: %d bytes, %d runs", got, runs)
	}
	sink.want(true)
	before := frames()
	started := time.Now()
	until(t, "sound and pictures come", 15*time.Second, func() bool {
		got, _, _, _, _ := sink.figures()
		return got >= 64000 && frames() >= before+10
	})
	t.Logf("sound wanted: heard 1 s of it and %d more frames after %v", frames()-before, time.Since(started).Round(100*time.Millisecond))
	if st := s.Stats(); st.Restarts != 0 || st.LastError != "" {
		t.Errorf("opening it again for sound was counted as a failure: %+v", st)
	}
}

func TestLivePicturesComeWithoutTheSoundWhenTheSoundStopsThem(t *testing.T) {
	port := mediamtx(t)
	publish(t, port, true)
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	// An ffmpeg that fails whenever it is asked for the sound.
	bad := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\ncase \"$*\" in *pipe:5*) exit 1;; esac\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(bad, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	sink := &fakeSink{}
	frames, _ := liveSource(t, port, sink, bad)
	until(t, "pictures come", 20*time.Second, func() bool { return frames() >= 10 })
	if _, runs, ended, _, alone := sink.figures(); runs != blindRuns || ended != blindRuns || alone != 1 {
		t.Errorf("%d starts with sound, %d ended, told %d times to connect for itself", runs, ended, alone)
	}
}

// The camera announces sound, sends a little and then none: the pictures go on.
func TestLivePicturesGoOnWhenTheSoundEnds(t *testing.T) {
	port := mediamtx(t)
	url := fmt.Sprintf("rtsp://127.0.0.1:%d/test", port)
	cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-re", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25",
		"-re", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=16000:duration=20", "-c:a", "aac",
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-g", "25", "-pix_fmt", "yuv420p",
		"-max_interleave_delta", "500000", "-f", "rtsp", "-rtsp_transport", "tcp", url)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() }) //nolint:errcheck
	o := Options{FFprobe: "ffprobe", Transport: "tcp"}
	until(t, "the stream is up", 15*time.Second, func() bool {
		_, err := probe(context.Background(), &o, url, true)
		return err == nil
	})
	sink := &fakeSink{}
	frames, s := liveSource(t, port, sink, "")
	until(t, "pictures come", 15*time.Second, func() bool { return frames() >= 5 })
	until(t, "some sound comes", 10*time.Second, func() bool { n, _, _, _, _ := sink.figures(); return n > 0 })
	time.Sleep(20 * time.Second) // the sound has ended by now
	heard, _, _, _, _ := sink.figures()
	before := frames()
	time.Sleep(12 * time.Second) // longer than the stall time
	after, _, _, _, _ := sink.figures()
	t.Logf("%d bytes of sound, then %d more; %d frames in 12 s without sound; %+v", heard, after-heard, frames()-before, s.Stats())
	if heard == 0 || after != heard {
		t.Errorf("the sound did not end as the test meant: %d then %d bytes", heard, after)
	}
	if n := frames() - before; n < 50 || s.Stats().Restarts != 0 {
		t.Errorf("%d frames in 12 s after the sound ended, %d restarts", n, s.Stats().Restarts)
	}
}
