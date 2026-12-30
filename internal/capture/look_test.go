package capture

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestFailuresAreSortedWithoutTheirText(t *testing.T) {
	for text, want := range map[string]Failure{
		"method DESCRIBE failed: 401 Unauthorized":   FailureRefusedLogin,
		"Server returned 403 Forbidden":              FailureRefusedLogin,
		"method DESCRIBE failed: 404 Not Found":      FailureNoStream,
		"Connection refused":                         FailureNoAnswer,
		"Failed to resolve hostname cam: no name":    FailureNoAnswer,
		"Invalid data found when processing input":   FailureUnknown,
		"could not reach the camera: no answer here": FailureUnknown,
	} {
		if got := FailureOf(errors.New(text)); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	if FailureOf(nil) != FailureUnknown {
		t.Error("no error was sorted as something")
	}
	if FailureOf(fmt.Errorf("wrapped: %w", &LookError{FailureNoStream})) != FailureNoStream {
		t.Error("a wrapped look error lost its kind")
	}
}

func TestAWordInAnAddressIsNotTheReason(t *testing.T) {
	got := failureOfProgram("rtsp://timeout:refused@unreachable/x: Invalid data found when processing input")
	if got != FailureNoPicture {
		t.Errorf("sorted as %v", got)
	}
}

func TestWhatFfprobeSaysIsRead(t *testing.T) {
	s, err := parseSeen([]byte(`{"streams":[{"codec_type":"audio","codec_name":"aac"},
		{"codec_type":"video","codec_name":"h264","width":640,"height":360,"avg_frame_rate":"0/0","r_frame_rate":"15/1"}]}`))
	if err != nil || s.Width != 640 || s.Height != 360 || s.Codec != "h264" || s.FPS != 15 || !s.Audio {
		t.Errorf("%+v, %v", s, err)
	}
	for _, bad := range []string{`{"streams":[]}`, `{"streams":[{"codec_type":"audio"}]}`, `not json`} {
		if _, err := parseSeen([]byte(bad)); FailureOf(err) != FailureNoPicture {
			t.Errorf("%s: %v", bad, err)
		}
	}
	for f := FailureUnknown; f <= FailureNoTool; f++ {
		if strings.Contains((&LookError{f}).Error(), "://") {
			t.Error("an error text holds an address")
		}
	}
}
