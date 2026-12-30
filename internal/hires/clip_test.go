package hires

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const clipBase = 1798140000 // the clock time of a test ring's first file

func at(s float64) time.Time { return time.Unix(0, int64((clipBase+s)*1e9)) }

// testRing is a ring holding `seconds` of made-up stream, one file a second,
// stamped with clock times as a live ring's files are.
func testRing(t *testing.T, seconds int, video, sound []string) *Ring {
	t.Helper()
	need(t)
	dir := t.TempDir()
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25"}
	if sound != nil {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=16000")
	}
	args = append(args, "-t", strconv.Itoa(seconds))
	args = append(args, video...)
	args = append(args, sound...)
	list := filepath.Join(dir, "list-0000.csv")
	args = append(args, "-output_ts_offset", strconv.Itoa(clipBase), "-f", "segment", "-segment_time", "1",
		"-segment_format", "matroska", "-segment_list", list, "-segment_list_type", "csv",
		filepath.Join(dir, "seg-0000-%06d.mkv"))
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("could not make the test stream: %v: %s", err, out)
	}
	r := &Ring{o: RingOptions{Dir: dir, Keep: 5 * time.Minute, Wait: 100 * time.Millisecond}}
	r.o.Options = r.o.Options.fixed()
	r.w, r.h = 320, 180
	var offset int64
	r.readList(context.Background(), list, &offset)
	if len(r.segs) < seconds-1 || r.segs[0].start < clipBase-1 || r.segs[0].start > clipBase+1 {
		t.Fatalf("the test ring holds %d files: %+v", len(r.segs), r.segs)
	}
	return r
}

var (
	h264 = []string{"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-pix_fmt", "yuv420p"}
	aac  = []string{"-c:a", "aac"}
)

type probed struct {
	video, audio, tag string
	seconds           float64
}

func probeClip(t *testing.T, path string) probed {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type,codec_name,codec_tag_string:format=duration",
		"-of", "compact", path).Output()
	if err != nil {
		t.Fatalf("the clip cannot be read: %v", err)
	}
	var p probed
	for _, line := range strings.Split(string(out), "\n") {
		f := map[string]string{}
		for _, kv := range strings.Split(strings.TrimSpace(line), "|") {
			k, v, _ := strings.Cut(kv, "=")
			f[k] = v
		}
		switch {
		case f["codec_type"] == "video":
			p.video, p.tag = f["codec_name"], f["codec_tag_string"]
		case f["codec_type"] == "audio":
			p.audio = f["codec_name"]
		case f["duration"] != "":
			p.seconds, _ = strconv.ParseFloat(f["duration"], 64)
		}
	}
	// All of it must decode.
	if out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "null", "-").CombinedOutput(); err != nil {
		t.Fatalf("the clip does not decode: %v: %s", err, out)
	}
	return p
}

// cut takes a clip and checks how long it is; it starts at a key frame, so it
// may be up to a file (1 s here) longer than asked.
func cut(t *testing.T, r *Ring, start, end, best, want float64) probed {
	t.Helper()
	path, done, err := r.Cut(context.Background(), at(start), at(end), at(best))
	if err != nil {
		t.Fatalf("no clip: %v", err)
	}
	p := probeClip(t, path)
	if p.seconds < want-0.2 || p.seconds > want+1.3 {
		t.Errorf("the clip is %.2f s long, want about %.1f", p.seconds, want)
	}
	done()
	noLeftovers(t, r)
	return p
}

func noLeftovers(t *testing.T, r *Ring) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(r.o.Dir, "cut-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestAClipsSpanIsTheVisitWithAMarginAndAtMostThirtySecondsAroundTheBestPicture(t *testing.T) {
	for _, c := range []struct{ start, end, best, from, to float64 }{
		{10, 15, 12, 7, 18},
		{10, 34, 20, 7, 37},    // exactly 30 s
		{10, 100, 50, 35, 65},  // around the best picture
		{10, 100, 11, 7, 37},   // kept inside the range at its start
		{10, 100, 99, 73, 103}, // and at its end
	} {
		from, to := clipSpan(at(c.start), at(c.end), at(c.best))
		if !from.Equal(at(c.from)) || !to.Equal(at(c.to)) {
			t.Errorf("visit %v to %v, best %v: %v to %v, want %v to %v", c.start, c.end, c.best,
				from.Sub(at(0)), to.Sub(at(0)), c.from, c.to)
		}
	}
	if from, to := clipSpan(at(10), at(100), time.Time{}); !from.Equal(at(7)) || !to.Equal(at(37)) {
		t.Errorf("with no best picture: %v to %v", from.Sub(at(0)), to.Sub(at(0)))
	}
}

func TestAClipCoversTheVisitWithItsSound(t *testing.T) {
	r := testRing(t, 25, h264, aac)
	p := cut(t, r, 10, 15, 12, 11)
	if p.video != "h264" || p.audio != "aac" || p.tag != "avc1" {
		t.Errorf("the clip holds %+v", p)
	}
	// The gap between the streams is added to the visit's times.
	r.known, r.gap = true, -5
	cut(t, r, 10, 15, 12, 11)
}

func TestAStreamWithoutSoundMakesAClipWithoutSound(t *testing.T) {
	r := testRing(t, 15, h264, nil)
	if p := cut(t, r, 5, 8, 6, 9); p.audio != "" {
		t.Errorf("the clip holds %+v", p)
	}
}

func TestALongVisitsClipIsCappedAtThirtySeconds(t *testing.T) {
	r := testRing(t, 50, h264, aac)
	cut(t, r, 5, 45, 25, 30)
}

func TestAClipComesOutWhenTheRingRemovesItsFilesDuringTheCut(t *testing.T) {
	for name, link := range map[string]func(string, string) error{
		"linked": nil,
		"copied": func(string, string) error { return errors.New("no links here") },
	} {
		t.Run(name, func(t *testing.T) {
			r := testRing(t, 20, h264, aac)
			r.link = link
			r.cutting = func() {
				for _, s := range r.segs {
					if err := os.Remove(s.path); err != nil {
						t.Error(err)
					}
				}
			}
			cut(t, r, 8, 12, 10, 10)
		})
	}
}

func TestARingThatHoldsNothingOfAVisitMakesNoClip(t *testing.T) {
	r := testRing(t, 15, h264, nil)
	for name, span := range map[string][2]float64{"long gone": {-100, -90}, "only its margin": {-4, -2}, "not yet": {100, 110}} {
		path, done, err := r.Cut(context.Background(), at(span[0]), at(span[1]), at(span[0]))
		if !errors.Is(err, ErrNoClip) || path != "" || done != nil {
			t.Errorf("%s: %q, %v", name, path, err)
		}
	}
	noLeftovers(t, r)
	empty := &Ring{o: RingOptions{Dir: t.TempDir(), Wait: 10 * time.Millisecond}}
	if _, _, err := empty.Cut(context.Background(), at(1), at(2), at(1)); !errors.Is(err, ErrNoClip) {
		t.Errorf("an empty ring: %v", err)
	}
}

func TestAClipWhoseStartIsGoneUsesWhatIsThere(t *testing.T) {
	r := testRing(t, 20, h264, nil)
	r.segs = r.segs[9:]    // from 10 s on: the first file is at 0 s and is thrown away
	cut(t, r, 5, 15, 8, 8) // asked 2 to 18, held from 10
	// The thirty seconds around the best picture are gone, a later part of the
	// visit is not.
	r = testRing(t, 50, h264, nil)
	r.segs = r.segs[39:]
	cut(t, r, 0, 47, 2, 10)
}

func TestTheSoundOfAClipIsSpacedEvenly(t *testing.T) {
	r := testRing(t, 12, h264, aac)
	// Stamp the sound unevenly, as packets arriving in bursts are.
	for _, s := range r.segs {
		tmp := s.path + ".tmp"
		out, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-copyts", "-i", s.path, "-map", "0", "-c", "copy",
			"-bsf:a", `setts=ts=PTS+mod(N\,3)*20`, "-f", "matroska", tmp).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if err := os.Rename(tmp, s.path); err != nil {
			t.Fatal(err)
		}
	}
	path, done, err := r.Cut(context.Background(), at(4), at(6), at(5))
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "packet=pts_time", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var times []float64
	for _, f := range strings.Fields(string(out)) {
		v, err := strconv.ParseFloat(strings.TrimSuffix(f, ","), 64)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, v)
	}
	if len(times) < 80 {
		t.Fatalf("only %d sound packets", len(times))
	}
	uneven := 0
	for i := 2; i < len(times); i++ {
		if math.Abs(times[i]-times[i-1]-0.064) > 0.003 {
			uneven++
		}
	}
	// The files' seams may leave a step or two.
	if uneven > len(r.segs) {
		t.Errorf("%d of %d steps in the sound are uneven", uneven, len(times))
	}
}

func TestAnHEVCClipIsTaggedSoThatPlayersShowIt(t *testing.T) {
	need(t)
	if out, _ := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output(); !strings.Contains(string(out), "libx265") {
		t.Skip("this ffmpeg cannot make HEVC: skipping")
	}
	r := testRing(t, 10, []string{"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "keyint=25:min-keyint=25:log-level=error", "-pix_fmt", "yuv420p"}, nil)
	if p := cut(t, r, 4, 5, 4, 7); p.video != "hevc" || p.tag != "hvc1" {
		t.Errorf("the clip holds %+v", p)
	}
}

func TestTheRingCopiesSoundOnlyWhenItIsWanted(t *testing.T) {
	want := false
	r := &Ring{o: RingOptions{Dir: t.TempDir(), URL: "rtsp://h/x", Transport: "tcp"}}
	for _, sound := range []func() bool{nil, func() bool { return want }} {
		r.o.Sound = sound
		args, _ := r.args(0, r.wantSound())
		if slices.Contains(args, "0:a:0?") {
			t.Errorf("sound is copied unasked: %v", args)
		}
	}
	want = true
	if args, _ := r.args(0, r.wantSound()); !strings.Contains(fmt.Sprint(args), "-map 0:v:0 -map 0:a:0? -copyinkf:a") {
		t.Errorf("no sound: %v", args)
	}
	r.mute = true
	if r.wantSound() {
		t.Error("sound that cannot be written is still asked for")
	}
}

func TestFilesLeftByACutAreClearedAway(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, "cut-123")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "seg-0000-000001.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean(dir)
	if _, err := os.Stat(left); err == nil {
		t.Error("a cut's folder was left")
	}
}
