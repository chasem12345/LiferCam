package web

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The frame times read from the file are the ones ffprobe reads, also where
// the frames are unevenly apart, stored out of order, or the video waits for
// the sound.
func TestTheFrameTimesAreReadFromTheClip(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not here")
		}
	}
	for name, extra := range map[string][]string{
		"even":         {"-bf", "0"},
		"uneven":       {"-bf", "0", "-vf", "setpts=PTS+0.015*mod(N\\,3)/TB", "-fps_mode", "passthrough", "-video_track_timescale", "90000"},
		"out of order": {"-bf", "2"},
		"late":         {"-bf", "0", "-output_ts_offset", "0.5", "-avoid_negative_ts", "disabled"},
	} {
		path := filepath.Join(t.TempDir(), "c.mp4")
		args := append([]string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=25", "-t", "1",
			"-c:v", "libx264", "-pix_fmt", "yuv420p"}, extra...)
		if out, err := exec.Command("ffmpeg", append(args, "-movflags", "+faststart", path)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts_time", "-of", "csv=p=0", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		var probed []float64
		for _, line := range strings.Fields(string(out)) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(line, ","), 64)
			if err != nil {
				t.Fatal(err)
			}
			probed = append(probed, v)
		}
		slices.Sort(probed)
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		st, _ := file.Stat()
		got := mp4FrameTimes(file, st.Size())
		if len(got) != len(probed) {
			t.Fatalf("%s: %d frames, ffprobe %d", name, len(got), len(probed))
		}
		for i := range got {
			if math.Abs(got[i]-probed[i]) > 0.002 {
				t.Errorf("%s: frame %d at %.4f, ffprobe %.4f", name, i, got[i], probed[i])
				break
			}
		}
	}
}

func TestADamagedFileHasNoFrameTimes(t *testing.T) {
	for _, data := range []string{"", "0123456789", "\x00\x00\x00\x08moov", "\x7f\xff\xff\xffmoov0000", "\x00\x00\x00\x01moov\xff\xff\xff\xff\xff\xff\xff\xff"} {
		if got := mp4FrameTimes(strings.NewReader(data), int64(len(data))); got != nil {
			t.Errorf("%q: %v", data, got)
		}
	}
}
