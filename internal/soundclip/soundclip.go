// Package soundclip makes the files and playback of a heard bird's sound: the
// short recording kept, the cleaned-up version played, and the picture of the
// sound (picture.go). ffmpeg is run as a separate program for the sound; the
// program holds no encoder of its own.
package soundclip

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

const (
	// Rate is the rate of the samples handed in.
	Rate = 32_000
	// keptRate is the camera's own rate: nothing above 8 kHz is there to keep.
	keptRate = 16_000
	// Bitrate of the kept AAC. At 16 kHz mono, 48 kb/s came within half a dB
	// of the sound it was made from between 1 and 8 kHz, where 32 kb/s was
	// about 1 dB off. A second is about 6 KB.
	Bitrate = 48_000

	// HighPass is the corner below which playback is turned down: rumble, wind
	// and traffic lie mostly under it and most feeder birds sing above it. The
	// slope is gentle (12 dB an octave), so that a low voice, a dove's, is
	// quieter but still there; the raw sound has all of it.
	HighPass = 1000
	// loudTo is the level the loud parts of a cleaned clip are brought to, and
	// maxGain the most it is ever turned up (40 dB).
	loudTo  = 0.5
	maxGain = 100
)

func run(ctx context.Context, ffmpeg string, in io.Reader, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, ffmpeg, append([]string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y"}, args...)...)
	said := &bytes.Buffer{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, said
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(said.String())
		if len(text) > 500 {
			text = text[len(text)-500:]
		}
		return fmt.Errorf("ffmpeg: %v: %s", err, text)
	}
	return nil
}

// Encode writes samples (32 kHz mono) to dst as AAC in an .m4a file, with
// ffmpeg's own encoder.
func Encode(ctx context.Context, ffmpeg string, pcm []int16, dst string) error {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	raw := make([]byte, 2*len(pcm))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(raw[2*i:], uint16(v))
	}
	return run(ctx, ffmpeg, bytes.NewReader(raw), nil,
		"-f", "s16le", "-ar", strconv.Itoa(Rate), "-ac", "1", "-i", "pipe:0",
		"-c:a", "aac", "-b:a", strconv.Itoa(Bitrate), "-ar", strconv.Itoa(keptRate),
		"-movflags", "+faststart", "-f", "ipod", dst)
}

// Clean makes the version of a kept recording that is played: a WAV file with
// the low noise turned down and the whole of it turned up by one amount. One
// amount for the whole clip cannot pump, which ffmpeg's running normalisers
// (dynaudnorm, loudnorm) did on test recordings: their gain moved by 9 to 28 dB.
func Clean(ctx context.Context, ffmpeg, src string) ([]byte, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	out := &bytes.Buffer{}
	// "file:" keeps a path from being read as some other kind of address.
	if err := run(ctx, ffmpeg, nil, out, "-i", "file:"+src, "-map", "0:a:0", "-af", "highpass=f="+strconv.Itoa(HighPass),
		"-ar", strconv.Itoa(keptRate), "-ac", "1", "-f", "f32le", "pipe:1"); err != nil {
		return nil, err
	}
	raw := out.Bytes()
	if len(raw) < 4 {
		return nil, errors.New("the recording holds no sound")
	}
	samples := make([]float32, len(raw)/4)
	for i := range samples {
		samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	return wav(samples, gain(samples), keptRate), nil
}

// gain is how much to turn a clip up: what brings its loud parts to loudTo.
// The loudest thousandth is left out of the reckoning, so that one click does
// not keep a whole clip quiet; it is clipped instead.
func gain(samples []float32) float64 {
	levels := make([]float32, len(samples))
	for i, v := range samples {
		levels[i] = max(v, -v)
	}
	slices.Sort(levels)
	loud := float64(levels[len(levels)*999/1000])
	if loud <= 0 {
		return 1
	}
	return min(loudTo/loud, maxGain)
}

// wav is a 16-bit mono WAV file of samples turned up by g.
func wav(samples []float32, g float64, rate int) []byte {
	n := 2 * len(samples)
	b := make([]byte, 44+n)
	le := binary.LittleEndian
	copy(b, "RIFF")
	le.PutUint32(b[4:], uint32(36+n))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1) // plain samples
	le.PutUint16(b[22:], 1) // one channel
	le.PutUint32(b[24:], uint32(rate))
	le.PutUint32(b[28:], uint32(2*rate))
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(n))
	for i, v := range samples {
		x := max(-32767, min(32767, math.Round(float64(v)*g*32767)))
		le.PutUint16(b[44+2*i:], uint16(int16(x)))
	}
	return b
}
