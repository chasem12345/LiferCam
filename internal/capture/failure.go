package capture

import (
	"errors"
	"strings"
)

// Failure is what is wrong with a camera, without any of the text that said so:
// that text can hold the camera's address.
type Failure int

const (
	FailureUnknown      Failure = iota
	FailureRefusedLogin         // the user name or password was not accepted
	FailureNoStream             // the camera has no stream at that address
	FailureNoAnswer             // nothing answers there
	FailureNoPicture            // it answered but sent no picture
	FailureNoTool               // ffprobe or ffmpeg is not installed
)

// FailureOf sorts an error from Look, Still, Open or a running camera. The
// refusals are looked for first: a text can say both "refused" and why.
func FailureOf(err error) Failure {
	if err == nil {
		return FailureUnknown
	}
	var le *LookError
	if errors.As(err, &le) {
		return le.Failure
	}
	return failureOfText(err.Error())
}

func failureOfText(text string) Failure {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "401 unauthorized"), strings.Contains(t, "authorization failed"), strings.Contains(t, "403 forbidden"):
		return FailureRefusedLogin
	case strings.Contains(t, "404 not found"):
		return FailureNoStream
	case strings.Contains(t, "refused"), strings.Contains(t, "timed out"), strings.Contains(t, "timeout"),
		strings.Contains(t, "no route"), strings.Contains(t, "unreachable"), strings.Contains(t, "no such host"),
		strings.Contains(t, "failed to resolve"):
		return FailureNoAnswer
	}
	return FailureUnknown
}
