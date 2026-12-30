package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// probeTimeout is how long ffprobe may take to look at an input. A camera
// that does not answer in this time is reported as unreachable.
const probeTimeout = 10 * time.Second

// Info is what ffprobe says about the video stream of an input.
type Info struct {
	Width, Height int
	Codec         string
	FPS           float64 // 0 when the stream does not say
	Sound         bool    // there is a sound track
}

type probeJSON struct {
	Streams []struct {
		Type   string `json:"codec_type"`
		Codec  string `json:"codec_name"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Avg    string `json:"avg_frame_rate"`
		R      string `json:"r_frame_rate"`
	} `json:"streams"`
}

// parseRate reads an ffprobe rate such as "25/1" or "30000/1001".
func parseRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	if !ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if err1 != nil || err2 != nil || d == 0 {
		return 0
	}
	return n / d
}

// probe asks ffprobe for the size, codec and frame rate of the first video
// stream, and whether there is a sound track. For a live camera the RTSP transport is passed along so the probe
// reaches it the same way ffmpeg will.
func probe(ctx context.Context, o *Options, input string, live bool) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	args := []string{"-v", "error",
		"-show_entries", "stream=codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate",
		"-of", "json"}
	if live {
		args = append(args, "-rtsp_transport", o.Transport)
	}
	args = append(args, input)
	cmd := exec.CommandContext(ctx, o.FFprobe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		what := "could not read the recording " + input
		if live {
			what = "could not reach the camera at " + Redact(input)
		}
		if ctx.Err() != nil {
			return Info{}, fmt.Errorf("%s: no answer within %s", what, probeTimeout)
		}
		detail := strings.TrimSpace(scrub(stderr.String(), input))
		if detail == "" {
			detail = scrub(err.Error(), input)
		}
		return Info{}, fmt.Errorf("%s: %s", what, tail(detail, 400))
	}
	var p probeJSON
	if err := json.Unmarshal(stdout.Bytes(), &p); err != nil {
		return Info{}, fmt.Errorf("ffprobe gave output that is not JSON: %v", err)
	}
	v, sound := -1, false
	for i, s := range p.Streams {
		switch {
		case s.Type == "video" && v < 0:
			v = i
		case s.Type == "audio":
			sound = true
		}
	}
	if v < 0 || p.Streams[v].Width <= 0 || p.Streams[v].Height <= 0 {
		return Info{}, fmt.Errorf("no video stream found in %s", Redact(input))
	}
	s := p.Streams[v]
	fps := parseRate(s.Avg)
	if fps <= 0 {
		fps = parseRate(s.R)
	}
	return Info{Width: s.Width, Height: s.Height, Codec: s.Codec, FPS: fps, Sound: sound}, nil
}

// tail keeps the last n bytes of s.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "..." + s[len(s)-n:]
}
