package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/child"
)

// RecordOptions says which camera to copy to disk and where.
type RecordOptions struct {
	URL    string
	Camera string // used in the file names
	Dir    string // where the files go; made if missing
	// SegmentSeconds is the length of each file (default 600).
	SegmentSeconds int
	// Duration stops the recording after this long; 0 records until the
	// context is cancelled.
	Duration time.Duration
	// Transport is the RTSP transport, "tcp" (default) or "udp".
	Transport string
	FFmpeg    string // program path, default "ffmpeg"
}

// stopGrace is how long ffmpeg gets to finish the file it is writing after
// it is asked to stop, before it is killed.
const stopGrace = 8 * time.Second

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// fileNamePattern is the ffmpeg strftime pattern for the segment files. The
// camera name is cut down to plain characters: a "%" in it would otherwise be
// read by ffmpeg as a time field.
func (o *RecordOptions) fileNamePattern() string {
	name := unsafeName.ReplaceAllString(o.Camera, "_")
	if name == "" {
		name = "camera"
	}
	return filepath.Join(o.Dir, name+"-%Y%m%d-%H%M%S.mkv")
}

// recordArgs builds the ffmpeg command line. The video and audio are copied
// as they are (no re-encoding, so it costs almost no processor time and the
// footage is exactly what the camera sent). Matroska is used because a file
// cut short by a crash (kill -9, power cut) can still be opened and decoded:
// it is written cluster by cluster and has no index at the end that must be
// finished. flush_packets=1 makes ffmpeg write every packet out at once, so a
// crash loses no more than the packet in flight (without it the last 32 KB or
// more can be missing and the last cluster is cut mid-way, which ffmpeg
// reports as "File ended prematurely"). A hard-killed file has no duration in
// its header; that is the only thing it lacks.
//
// -copyinkf:a is needed for sound. When copying, ffmpeg throws away every
// packet of a stream until one marked as a key packet arrives, and some
// cameras (the Reolink this was found on) send AAC with no packet marked, so
// without it the file has a sound track with nothing in it. It changes nothing
// for a camera with no sound.
func (o *RecordOptions) recordArgs() []string {
	return []string{"-hide_banner", "-nostdin", "-loglevel", "warning",
		"-rtsp_transport", o.Transport, "-timeout", "10000000",
		"-i", o.URL, "-map", "0", "-c", "copy", "-copyinkf:a",
		"-f", "segment", "-segment_time", strconv.Itoa(o.SegmentSeconds),
		"-segment_format", "matroska", "-segment_format_options", "flush_packets=1",
		"-reset_timestamps", "1", "-strftime", "1", o.fileNamePattern()}
}

// Record copies a camera's stream into files in Dir, one every SegmentSeconds,
// until the context is cancelled or Duration has passed. Ending either way is
// not an error: ffmpeg is asked to stop with an interrupt and given a few
// seconds to close the last file properly, then killed. An error means
// ffmpeg could not start or stopped by itself; its text has the camera
// password hidden.
func Record(ctx context.Context, o RecordOptions) error {
	if o.URL == "" {
		return errors.New("record: no camera URL given")
	}
	if o.Dir == "" {
		return errors.New("record: no directory given")
	}
	if o.SegmentSeconds <= 0 {
		o.SegmentSeconds = 600
	}
	if o.Transport == "" {
		o.Transport = "tcp"
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return fmt.Errorf("record: could not make the folder %s: %v", o.Dir, err)
	}
	rctx := ctx
	if o.Duration > 0 {
		var cancel context.CancelFunc
		rctx, cancel = context.WithTimeout(ctx, o.Duration)
		defer cancel()
	}
	cmd := exec.CommandContext(rctx, o.FFmpeg, o.recordArgs()...)
	child.Tie(cmd)
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill() // no interrupts on this system
		}
		return nil
	}
	cmd.WaitDelay = stopGrace
	tailText := &tailBuffer{max: 4096}
	cmd.Stderr = tailText
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("record: could not start ffmpeg (%s): %v", o.FFmpeg, scrub(err.Error(), o.URL))
	}
	err := cmd.Wait()
	if rctx.Err() != nil {
		// We asked it to stop; ffmpeg's exit status after an interrupt
		// is not a failure.
		return nil
	}
	if err != nil {
		return fmt.Errorf("record: ffmpeg stopped on its own for camera at %s: %v: %s",
			Redact(o.URL), err, strings.TrimSpace(scrub(tailText.String(), o.URL)))
	}
	return nil
}
