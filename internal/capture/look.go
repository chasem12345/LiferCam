package capture

// Looking at a camera once, for the page that adds it: what each stream is, and
// one picture, without starting to watch it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Seen is what one stream of a camera turned out to be.
type Seen struct {
	Info
	Audio bool // the stream carries sound
}

// LookError says why a camera could not be looked at. It holds no address,
// user name or password, and none of ffmpeg's text.
type LookError struct{ Failure Failure }

func (e *LookError) Error() string {
	switch e.Failure {
	case FailureRefusedLogin:
		return "the camera refused the user name or password"
	case FailureNoStream:
		return "the camera has no stream at that address"
	case FailureNoAnswer:
		return "the camera does not answer"
	case FailureNoPicture:
		return "the camera answered but sent no picture"
	case FailureNoTool:
		return "ffmpeg is not installed"
	}
	return "the camera could not be read"
}

// Look asks ffprobe what a camera's stream is. It takes at most about 10 s.
func Look(ctx context.Context, address, transport string) (Seen, error) {
	if transport == "" {
		transport = "tcp"
	}
	tctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "ffprobe", "-v", "error",
		"-show_entries", "stream=codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate",
		"-of", "json", "-rtsp_transport", transport, address)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return Seen{}, &LookError{FailureNoTool}
		case tctx.Err() != nil:
			// Silence: a camera that takes the connection did answer.
			if ctx.Err() == nil && takesConnections(ctx, address) {
				return Seen{}, &LookError{FailureNoPicture}
			}
			return Seen{}, &LookError{FailureNoAnswer}
		}
		return Seen{}, &LookError{failureOfProgram(stderr.String())}
	}
	return parseSeen(stdout.Bytes())
}

// anyAddress matches scheme://anything up to a space or quote.
var anyAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)

// failureOfProgram sorts what ffmpeg or ffprobe wrote. Addresses are taken out
// first, so that a word in a user name or a host is not taken for the reason.
func failureOfProgram(text string) Failure {
	f := failureOfText(anyAddress.ReplaceAllString(text, ""))
	if f == FailureUnknown {
		return FailureNoPicture // something answered, and nothing came of it
	}
	return f
}

func takesConnections(ctx context.Context, address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "554"
		if strings.EqualFold(u.Scheme, "rtsps") {
			port = "322"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// parseSeen reads ffprobe's answer: the first video stream, and whether there
// is sound beside it.
func parseSeen(raw []byte) (Seen, error) {
	var doc struct {
		Streams []struct {
			Type   string `json:"codec_type"`
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Avg    string `json:"avg_frame_rate"`
			R      string `json:"r_frame_rate"`
		} `json:"streams"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return Seen{}, &LookError{FailureNoPicture}
	}
	var out Seen
	found := false
	for _, s := range doc.Streams {
		switch {
		case s.Type == "audio":
			out.Audio = true
		case s.Type == "video" && !found && s.Width > 0 && s.Height > 0:
			found = true
			fps := parseRate(s.Avg)
			if fps <= 0 {
				fps = parseRate(s.R)
			}
			out.Info = Info{Width: s.Width, Height: s.Height, Codec: s.Codec, FPS: fps}
		}
	}
	if !found {
		return Seen{}, &LookError{FailureNoPicture}
	}
	return out, nil
}

// stillLimit is more than a small JPEG can need.
const stillLimit = 4 << 20

// Still takes one picture from a camera's stream, as a JPEG no wider than 480
// pixels. It takes at most about 10 s.
func Still(ctx context.Context, address, transport string) ([]byte, error) {
	if transport == "" {
		transport = "tcp"
	}
	tctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "ffmpeg", "-hide_banner", "-nostdin", "-loglevel", "error",
		"-rtsp_transport", transport, "-i", address, "-an", "-frames:v", "1",
		"-vf", "scale='min(480,iw)':-2", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, &LookError{FailureNoTool}
		}
		if tctx.Err() != nil {
			return nil, &LookError{FailureNoPicture}
		}
		return nil, &LookError{failureOfProgram(stderr.String())}
	}
	if stdout.Len() == 0 || stdout.Len() > stillLimit {
		return nil, &LookError{FailureNoPicture}
	}
	return stdout.Bytes(), nil
}
