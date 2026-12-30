package hires

// Video clips of visits, cut out of the ring by copying: nothing is decoded or
// encoded.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// ClipMargin is how much of the stream a clip holds before the visit
	// started and after it ended.
	ClipMargin = 3 * time.Second
	// ClipMax is the longest stretch a clip is asked to cover. Copying can only
	// start at a key frame, so a clip may be a few seconds longer.
	ClipMax = 30 * time.Second
)

// ErrNoClip means the ring holds nothing of the visit any more (or yet).
var ErrNoClip = errors.New("the large stream on disk holds nothing of this visit")

// cutTimeout is the longest one clip may take to cut.
const cutTimeout = time.Minute

// seamGap is the largest pause between two files that still counts as the
// stream going on; a longer one (a reconnect) is left out of a clip.
const seamGap = 1.0

// clipSpan is the stretch a visit's clip should cover: ClipMargin either side
// of the visit, and when that is more than ClipMax, ClipMax around the time of
// its best picture, kept inside that range.
func clipSpan(start, end, best time.Time) (from, to time.Time) {
	from, to = start.Add(-ClipMargin), end.Add(ClipMargin)
	if to.Sub(from) <= ClipMax {
		return from, to
	}
	at := from
	if !best.IsZero() {
		at = best.Add(-ClipMax / 2)
	}
	if at.Before(from) {
		at = from
	}
	if last := to.Add(-ClipMax); at.After(last) {
		at = last
	}
	return at, at.Add(ClipMax)
}

// Cut writes the MP4 clip of a visit that lasted from start to end, with its
// best picture taken at best, all as the watched stream told the time. It
// returns the file's path and a function that removes it (and everything else
// made for it), which the caller calls once it has taken the file. ErrNoClip
// means there is nothing of the visit to cut.
//
// ffmpeg reads only files made here, never the camera.
func (r *Ring) Cut(ctx context.Context, start, end, best time.Time) (path string, done func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, cutTimeout)
	defer cancel()
	from, to := clipSpan(start, end, best)

	r.mu.Lock()
	gap := 0.0
	if r.known {
		gap = r.gap
	}
	r.mu.Unlock()
	a, b := epoch(from)+gap, epoch(to)+gap
	r.reach(ctx, b) // what is not on disk by then is left out

	dir, err := os.MkdirTemp(r.o.Dir, "cut-")
	if err != nil {
		return "", nil, fmt.Errorf("a folder for the clip could not be made: %w", err)
	}
	done = func() { os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			done()
			path, done = "", nil
		}
	}()

	segs, b, err := r.hold(dir, a, b, epoch(start)+gap, epoch(end)+gap)
	if err != nil {
		return "", done, err
	}
	if r.cutting != nil {
		r.cutting()
	}

	// The files are joined by ffmpeg's concat demuxer. Each one's length is
	// given: the files' own timestamps are clock times, so the length written in
	// them is not one.
	var list strings.Builder
	length := 0.0
	for i, s := range segs {
		d := s.end - s.start
		if i+1 < len(segs) {
			if next := segs[i+1].start - s.start; next < d+seamGap {
				d = next
			}
			length += d
		} else {
			length += max(min(b, s.end)-s.start, 0.04)
		}
		fmt.Fprintf(&list, "file '%s'\nduration %s\n", filepath.Base(s.path), secs(max(d, 0.001)))
	}
	listFile := filepath.Join(dir, "list.txt")
	if err := os.WriteFile(listFile, []byte(list.String()), 0o644); err != nil {
		return "", done, fmt.Errorf("the clip's list of files could not be written: %w", err)
	}

	kinds, err := streamsOf(ctx, r.o.FFprobe, filepath.Join(dir, filepath.Base(segs[0].path)))
	if err != nil {
		return "", done, err
	}
	out := filepath.Join(dir, "clip.mp4")
	sound := kinds.audio == "aac" || kinds.audio == "mp3" || kinds.audio == "opus"
	err = r.join(ctx, listFile, out, length, kinds, sound)
	if err != nil && sound && ctx.Err() == nil {
		r.o.Log.Warn("a clip could not take the camera's sound; it is made without", "error", err)
		err = r.join(ctx, listFile, out, length, kinds, false)
	}
	if err != nil {
		return "", done, err
	}
	return out, done, nil
}

// hold puts the files of the stretch a to b into dir, where the ring cannot
// remove them, and returns them with the end of the stretch. start and end are
// the visit itself. When the stretch is gone but a later part of the visit is
// still kept, the clip is of that part.
func (r *Ring) hold(dir string, a, b, start, end float64) ([]segment, float64, error) {
	link := r.link
	if link == nil {
		link = os.Link
	}
	type open struct {
		f    *os.File
		name string
	}
	var copies []open
	defer func() {
		for _, c := range copies {
			c.f.Close()
		}
	}()

	// Files are removed only with mu held. A link is made at once; where links
	// are not possible the file is opened, which keeps its contents until it has
	// been copied, outside the lock.
	var segs []segment
	r.mu.Lock()
	err := func() error {
		if len(r.between(start, max(end, start+0.001))) == 0 {
			return ErrNoClip
		}
		found := r.between(a, b)
		if len(found) == 0 {
			margin := ClipMargin.Seconds()
			held := r.between(start-margin, end+margin)[0].start
			b = min(end+margin, held+ClipMax.Seconds())
			found = r.between(held, b)
		}
		for _, f := range found {
			to := filepath.Join(dir, filepath.Base(f.path))
			if link(f.path, to) != nil {
				file, err := os.Open(f.path)
				if err != nil {
					return fmt.Errorf("a file of the large stream could not be read: %w", err)
				}
				copies = append(copies, open{file, to})
			}
		}
		segs = found // between made a new slice: safe to use without the lock
		return nil
	}()
	r.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}

	for _, c := range copies {
		to, err := os.Create(c.name)
		if err != nil {
			return nil, 0, fmt.Errorf("a file of the large stream could not be copied: %w", err)
		}
		_, err = io.Copy(to, c.f)
		if cerr := to.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, 0, fmt.Errorf("a file of the large stream could not be copied: %w", err)
		}
	}
	return segs, b, nil
}

type streams struct {
	video, audio, profile string
	rate                  int // sound samples a second
}

func streamsOf(ctx context.Context, ffprobe, path string) (streams, error) {
	var s streams
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error",
		"-show_entries", "stream=codec_type,codec_name,profile,sample_rate", "-of", "compact=p=0", path).Output()
	if err != nil {
		return s, fmt.Errorf("a file of the large stream cannot be read: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := map[string]string{}
		for _, kv := range strings.Split(strings.TrimSpace(line), "|") {
			k, v, _ := strings.Cut(kv, "=")
			f[k] = v
		}
		switch {
		case f["codec_type"] == "video" && s.video == "":
			s.video = f["codec_name"]
		case f["codec_type"] == "audio" && s.audio == "":
			s.audio, s.profile = f["codec_name"], f["profile"]
			s.rate, _ = strconv.Atoi(f["sample_rate"])
		}
	}
	if s.video == "" {
		return s, errors.New("a file of the large stream has no picture")
	}
	return s, nil
}

// evenSound is the setts expression that spaces AAC sound evenly, or "". The
// ring stamps each packet as it arrives, and they arrive in bursts, which
// players can make audible. Every AAC packet holds the same number of samples,
// so each is put where it belongs, unless that is more than half a second from
// its stamp (sound that was lost). Only the times change, not the sound.
func evenSound(k streams) string {
	if k.audio != "aac" || k.rate <= 0 {
		return ""
	}
	samples := 1024
	if strings.HasPrefix(k.profile, "HE") {
		samples = 2048
	}
	at := fmt.Sprintf(`STARTPTS+N*%d/%d/TB`, samples, k.rate)
	return fmt.Sprintf(`setts=ts=if(lt(abs(%s-PTS)\,0.5/TB)\,%s\,PTS)`, at, at)
}

// join copies the listed files into one MP4 of length seconds.
func (r *Ring) join(ctx context.Context, list, out string, length float64, k streams, sound bool) error {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y",
		"-protocol_whitelist", "file", "-f", "concat", "-safe", "1", "-i", list, "-map", "0:v:0"}
	if sound {
		// The ring's files keep the camera's packet marks, so the sound needs
		// -copyinkf:a here as well (see args in ring.go).
		args = append(args, "-map", "0:a:0?", "-copyinkf:a")
	}
	args = append(args, "-c", "copy")
	if k.video == "hevc" {
		args = append(args, "-tag:v", "hvc1") // without it some players show nothing
	}
	if even := evenSound(k); sound && even != "" {
		args = append(args, "-bsf:a", even)
	}
	args = append(args, "-t", secs(length), "-movflags", "+faststart", "-f", "mp4", out)
	var errText bytes.Buffer
	cmd := exec.CommandContext(ctx, r.o.FFmpeg, args...)
	cmd.Stderr = &errText
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(errText.String())
		if len(text) > 300 {
			text = text[:300]
		}
		return fmt.Errorf("ffmpeg could not cut the clip: %v: %s", err, text)
	}
	return nil
}
