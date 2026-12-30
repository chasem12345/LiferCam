package hires

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"os/exec"
	"strconv"
	"strings"
)

// size asks ffprobe for a recording's picture size and length in seconds (0
// when the file does not say, as a recording cut short by a crash does not).
func size(ctx context.Context, ffprobe, path string) (w, h int, seconds float64, err error) {
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height:format=duration", "-of", "default=noprint_wrappers=1", path).Output()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("the recording %s cannot be read: %v", path, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "width":
			w, _ = strconv.Atoi(v)
		case "height":
			h, _ = strconv.Atoi(v)
		case "duration":
			seconds, _ = strconv.ParseFloat(v, 64)
		}
	}
	if w <= 0 || h <= 0 {
		return 0, 0, 0, fmt.Errorf("the recording %s has no picture ffprobe can size", path)
	}
	return w, h, seconds, nil
}

func secs(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

// pull decodes one frame of a recording, the first at or after `at` seconds,
// and returns the part of it inside r. ffmpeg jumps to the key frame before
// that moment and decodes forward to it, so the cost is at most one key-frame
// spacing of decoding.
func pull(ctx context.Context, ffmpeg, path string, at float64, r image.Rectangle, threads int) (*image.RGBA, error) {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	if threads > 0 {
		args = append(args, "-threads", strconv.Itoa(threads))
	}
	args = append(args, "-ss", secs(max(at, 0)), "-i", path, "-an", "-frames:v", "1",
		"-vf", fmt.Sprintf("crop=%d:%d:%d:%d", r.Dx(), r.Dy(), r.Min.X, r.Min.Y),
		"-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1")
	var errText bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stderr = &errText
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg could not take a frame at %s s: %v: %s", secs(at), err, strings.TrimSpace(errText.String()))
	}
	if len(raw) < r.Dx()*r.Dy()*3 {
		return nil, fmt.Errorf("the recording has no frame at %s s", secs(at))
	}
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for i, j := 0, 0; j+3 < len(img.Pix); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = raw[i], raw[i+1], raw[i+2], 255
	}
	return img, nil
}

// greys decodes a stretch of a recording into tiny grey pictures, fps of them
// a second, the first at `from` seconds.
func greys(ctx context.Context, ffmpeg, path string, from, length, fps float64, tw, th int) ([][]byte, error) {
	var errText bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-nostdin", "-loglevel", "error",
		"-ss", secs(from), "-t", secs(length), "-i", path, "-an",
		"-vf", fmt.Sprintf("fps=%s,scale=%d:%d:flags=area,format=gray", strconv.FormatFloat(fps, 'f', -1, 64), tw, th),
		"-f", "rawvideo", "pipe:1")
	cmd.Stderr = &errText
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg could not read %s s from %s s: %v: %s", secs(length), secs(from), err, strings.TrimSpace(errText.String()))
	}
	n := tw * th
	var out [][]byte
	for i := 0; i+n <= len(raw); i += n {
		out = append(out, raw[i:i+n])
	}
	return out, nil
}
