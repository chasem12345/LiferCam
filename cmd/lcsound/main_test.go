package main

import (
	"context"
	"encoding/json"
	"flag"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/sound"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
}

func TestAFileIsDecodedTo32kHzMonoInPieces(t *testing.T) {
	needFFmpeg(t)
	path := filepath.Join(t.TempDir(), "tone:1.wav") // a colon must not be read as an address
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=16000:duration=3.5",
		"-ac", "2", "file:"+path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	total, pieces := 0, 0
	err = decode(context.Background(), path, "", func(x []float32) error {
		total, pieces = total+len(x), pieces+1
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pieces < 4 || math.Abs(float64(total-7*sound.SampleRate/2)) > 100 {
		t.Fatalf("%d samples in %d pieces", total, pieces)
	}
}

func TestAFileWithoutSoundOrMissingIsAnError(t *testing.T) {
	needFFmpeg(t)
	none := func([]float32) error { return nil }
	if err := decode(context.Background(), filepath.Join(t.TempDir(), "no.wav"), "", none); err == nil {
		t.Error("a missing file was decoded")
	}
}

func TestTheAllowFileHoldsOneIdALine(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "allow.txt")
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ids, err := readAllow(write("# here\r\navibase-AAAA\r\n\r\n  avibase-BBBB\n"))
	if err != nil || len(ids) != 2 || !ids["avibase-AAAA"] || !ids["avibase-BBBB"] {
		t.Fatalf("%v %v", ids, err)
	}
	for _, bad := range []string{"", "# only\n", "two words\n"} {
		if _, err := readAllow(write(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestTimesIntoAFileReadAsMinutesAndSeconds(t *testing.T) {
	if got := clock(9*time.Minute + 57500*time.Millisecond); got != "9:57.5" {
		t.Fatal(got)
	}
}

// The whole path (ffmpeg, windows, both models, calibration) against the
// reference tools/soundref/soundref.py writes with Python's ONNX Runtime and
// numpy. LIFERCAM_SOUND_REF names that JSON file.
func TestScoresAgreeWithThePythonReference(t *testing.T) {
	refFile, dir := os.Getenv("LIFERCAM_SOUND_REF"), os.Getenv("LIFERCAM_SOUND_MODELS")
	if refFile == "" || dir == "" {
		t.Skip("LIFERCAM_SOUND_REF and LIFERCAM_SOUND_MODELS are not both set")
	}
	needFFmpeg(t)
	raw, err := os.ReadFile(refFile)
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		File    string `json:"file"`
		Samples int    `json:"samples"`
		Windows []struct {
			Start int     `json:"start"`
			Top   [][]any `json:"top"` // [id, p]
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	m, err := sound.Load(dir, sound.Options{Threads: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var got []sound.WindowResult
	l := sound.NewListener(m, sound.ListenOptions{OnWindow: func(w sound.WindowResult) { got = append(got, w) }})
	total := 0
	if err := decode(context.Background(), ref.File, "", func(x []float32) error {
		total += len(x)
		_, err := l.Feed(context.Background(), x, time.Time{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	if total != ref.Samples || len(got) != len(ref.Windows) || len(got) == 0 {
		t.Fatalf("%d samples in %d windows, the reference has %d in %d", total, len(got), ref.Samples, len(ref.Windows))
	}
	sameTop, worst, compared := 0, 0.0, 0
	for i, w := range ref.Windows {
		if got[i].From != time.Duration(w.Start)*time.Second/sound.SampleRate {
			t.Fatalf("window %d starts at %v, the reference at sample %d", i, got[i].From, w.Start)
		}
		top := sound.Top(got[i].Scores, len(w.Top))
		if top[0].ID == w.Top[0][0].(string) {
			sameTop++
		} else {
			t.Errorf("window %d: top %s %.4f, the reference %v", i, top[0].ID, top[0].P, w.Top[0])
		}
		for _, pair := range w.Top {
			j := slices.IndexFunc(got[i].Scores, func(s sound.Score) bool { return s.ID == pair[0].(string) })
			d := math.Abs(got[i].Scores[j].P - pair[1].(float64))
			worst, compared = max(worst, d), compared+1
			if d > 0.01 {
				t.Errorf("window %d, %s: %.4f, the reference %.4f", i, pair[0], got[i].Scores[j].P, pair[1])
			}
		}
		t.Logf("window %2d  go %s %.6f  python %s %.6f", i, top[0].ID, top[0].P, w.Top[0][0], w.Top[0][1])
	}
	t.Logf("top-1 the same in %d of %d windows; largest difference over %d scores %.2g", sameTop, len(got), compared, worst)
}

func TestAFilterChainWorksOnTheSoundBeforeItIsResampled(t *testing.T) {
	needFFmpeg(t)
	path := filepath.Join(t.TempDir(), "tone.wav")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=50:sample_rate=16000:duration=3", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	peak := func(filter string) float32 {
		var p float32
		var all []float32
		if err := decode(context.Background(), path, filter, func(x []float32) error { all = append(all, x...); return nil }); err != nil {
			t.Fatal(err)
		}
		p = sound.Peak(all[sound.SampleRate:])
		return p
	}
	if plain, cut := peak(""), peak("highpass=f=1000"); cut > plain/20 {
		t.Fatalf("a 50 Hz tone peaks at %v, high-passed at %v", plain, cut)
	}
	if args := ffmpegArgs("a.wav", "highpass=f=150"); !slices.Contains(args, "highpass=f=150,aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono") {
		t.Fatal(args)
	}
}

func TestTheFilterFlagsParseAndFilterBeforeScoring(t *testing.T) {
	var o options
	fs := flag.NewFlagSet("lcsound", flag.ContinueOnError)
	define(fs, &o)
	if err := fs.Parse([]string{"-highpass", "300", "-lowpass", "10000", "-denoise", "2", "a.wav"}); err != nil {
		t.Fatal(err)
	}
	want := config.SoundFilter{HighpassHz: 300, LowpassHz: 10000, Denoise: 2}
	if o.clean != want || o.clean.Check() != nil || fs.Arg(0) != "a.wav" {
		t.Fatalf("%+v %v", o.clean, fs.Args())
	}
	hum := make([]float32, sound.SampleRate)
	for i := range hum {
		hum[i] = float32(0.5 * math.Sin(2*math.Pi*50*float64(i)/sound.SampleRate))
	}
	var got float32
	feed := cleaned(config.SoundFilter{HighpassHz: 300}, func(x []float32) error { got = sound.Peak(x[len(x)/2:]); return nil })
	if err := feed(hum); err != nil || got > 0.02 {
		t.Fatalf("50 Hz peaks at %v after the high-pass: %v", got, err)
	}
}
