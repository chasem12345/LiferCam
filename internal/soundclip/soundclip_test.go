package soundclip

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"math"
	"math/cmplx"
	"os/exec"
	"path/filepath"
	"testing"
)

func tone(hz, seconds, amp float64) []int16 {
	out := make([]int16, int(seconds*Rate))
	for i := range out {
		out[i] = int16(amp * 32767 * math.Sin(2*math.Pi*hz*float64(i)/Rate))
	}
	return out
}

func TestTheTransformPutsAToneInItsBin(t *testing.T) {
	x := make([]complex128, 64)
	for i := range x {
		x[i] = complex(math.Cos(2*math.Pi*5*float64(i)/64), 0)
	}
	fft(x)
	for k, v := range x {
		want := 0.0
		if k == 5 || k == 59 {
			want = 32
		}
		if math.Abs(cmplx.Abs(v)-want) > 1e-9 {
			t.Errorf("bin %d is %v, want %v", k, cmplx.Abs(v), want)
		}
	}
}

func TestATwoKilohertzToneIsALineAQuarterUpThePicture(t *testing.T) {
	img := Picture(tone(2000, 3, 0.5))
	if b := img.Bounds(); b.Dx() != 640 || b.Dy() != 160 {
		t.Fatalf("the picture is %v", b)
	}
	// 0 to 8 kHz over 160 rows: 2 kHz is 40 rows above the bottom edge.
	for _, x := range []int{10, 320, 630} {
		brightest := 0
		for y := range Height {
			if img.ColorIndexAt(x, y) > img.ColorIndexAt(x, brightest) {
				brightest = y
			}
		}
		if brightest != 119 && brightest != 120 {
			t.Errorf("column %d is brightest at row %d, want 119 or 120", x, brightest)
		}
		if img.ColorIndexAt(x, 20) != 0 || img.ColorIndexAt(x, 150) != 0 {
			t.Errorf("column %d is lit far from the tone", x)
		}
	}
}

func TestThePictureOfNothingAndOfSilenceIsStillAPicture(t *testing.T) {
	for _, pcm := range [][]int16{nil, make([]int16, Rate), tone(3000, 0.001, 0.5)} {
		var b bytes.Buffer
		if err := WritePicture(&b, pcm); err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(&b)
		if err != nil || img.Bounds().Dx() != Width || img.Bounds().Dy() != Height {
			t.Fatalf("%v %v", img, err)
		}
	}
}

func TestOneGainBringsTheLoudPartsUpAndAClickDoesNotHoldItBack(t *testing.T) {
	s := make([]float32, 100_000)
	for i := range s {
		s[i] = 0.01
	}
	s[50] = 1 // a click
	if g := gain(s); math.Abs(g-50) > 0.01 {
		t.Errorf("gain %v, want 50", g)
	}
	if g := gain(make([]float32, 100)); g != 1 {
		t.Errorf("silence is turned up %v", g)
	}
	s[0] = 0
	for i := range s {
		s[i] = 0.0001
	}
	if g := gain(s); g != maxGain {
		t.Errorf("gain %v, want the most, %v", g, float64(maxGain))
	}
	b := wav([]float32{0.5, -2}, 1, 16000)
	if len(b) != 48 || string(b[:4]) != "RIFF" || int16(binary.LittleEndian.Uint16(b[46:])) != -32767 {
		t.Errorf("wav % x", b)
	}
}

// peakOf is the loudest sample of a WAV file, and how strong the part at hz is.
func peakOf(wav []byte, hz float64) (peak, at float64) {
	var re, im float64
	n := (len(wav) - 44) / 2
	for i := range n {
		v := float64(int16(binary.LittleEndian.Uint16(wav[44+2*i:]))) / 32768
		peak = max(peak, math.Abs(v))
		re += v * math.Cos(2*math.Pi*hz*float64(i)/keptRate)
		im += v * math.Sin(2*math.Pi*hz*float64(i)/keptRate)
	}
	return peak, 2 * math.Hypot(re, im) / float64(n)
}

func TestARecordingIsKeptSmallAndPlayedCleanedUp(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	// A quiet bird at 3 kHz under a rumble at 100 Hz ten times as loud.
	pcm, rumble := tone(3000, 4, 0.02), tone(100, 4, 0.2)
	for i := range pcm {
		pcm[i] += rumble[i]
	}
	path := filepath.Join(t.TempDir(), "s.m4a")
	if err := Encode(context.Background(), "", pcm, path); err != nil {
		t.Fatal(err)
	}
	b, err := Clean(context.Background(), "", path)
	if err != nil {
		t.Fatal(err)
	}
	// 4 s at 16 kHz, give or take what AAC pads.
	if n := (len(b) - 44) / 2; n < 4*keptRate || n > 4*keptRate+4096 {
		t.Errorf("%d samples", n)
	}
	peak, birdAt := peakOf(b, 3000)
	_, rumbleAt := peakOf(b, 100)
	if peak < 0.4 || birdAt < 0.4 || rumbleAt > 0.05 {
		t.Errorf("peak %.3f, bird %.3f, rumble %.3f", peak, birdAt, rumbleAt)
	}
	if _, err := Clean(context.Background(), "", path+".gone"); err == nil {
		t.Error("a missing file was cleaned")
	}
}
