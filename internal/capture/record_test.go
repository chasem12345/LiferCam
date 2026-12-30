package capture

import (
	"fmt"
	"strings"
	"testing"
)

// The recordings of December 2026 all had a sound track with nothing in it:
// the camera sends AAC with no packet marked as a key packet, and ffmpeg's
// copy drops a stream's packets until one is. This holds the fix in place.
func TestTheRecorderKeepsSoundThatHasNoKeyPackets(t *testing.T) {
	o := RecordOptions{URL: "rtsp://h/x", Camera: "bird", Dir: t.TempDir(), SegmentSeconds: 600, Transport: "tcp"}
	if args := fmt.Sprint(o.recordArgs()); !strings.Contains(args, "-map 0 -c copy -copyinkf:a ") {
		t.Errorf("the sound would be dropped: %v", args)
	}
}
