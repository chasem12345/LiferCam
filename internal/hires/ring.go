package hires

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"lifercam/internal/child"
	"lifercam/internal/core"
)

// RingOptions are the settings of a Ring. Zero values mean the defaults.
type RingOptions struct {
	Options
	// URL is the camera's large stream.
	URL string
	// Dir is where the files are kept. It is made if missing, and files a
	// Ring left there before are removed. On a kit it should be in memory: the
	// ring writes the whole stream all the time.
	Dir string
	// Keep is how much of the stream is kept (5 min). A picture older than
	// this when its bird is named stays as the watched stream had it.
	Keep time.Duration
	// Remeasure is how often the gap between the streams is measured again
	// (10 min).
	Remeasure time.Duration
	// Wait is how long Improve waits for the stream to reach a moment that is
	// not on disk yet (4 s).
	Wait time.Duration
	// Transport is the RTSP transport, "tcp" (default) or "udp".
	Transport string
	// BackoffMin and BackoffMax bound the wait before ffmpeg is started again
	// after it stopped (1 s and 30 s).
	BackoffMin, BackoffMax time.Duration
	// Sound, when set and true, has the stream's sound kept beside the picture,
	// for video clips. It is asked all the time: a changed answer starts the
	// copy again (the camera's frames are not touched). Nil keeps no sound.
	Sound func() bool
}

// segment is one file of the ring: one key frame and the frames that hang on
// it. Times are seconds since 1970 by this computer's clock, stamped as the
// frames arrived.
type segment struct {
	path       string
	start, end float64
}

// clockStarts is the least a real clock stamp can be. The first file ffmpeg
// writes in a session starts at 0 and is not used.
const clockStarts = 1e9

// Ring keeps the last few minutes of a camera's large stream on disk, copied
// as the camera sends it and never decoded, and takes single frames out of it
// for the pictures of finished birds: what a live camera uses. It is safe for
// one goroutine calling Watch and another calling Improve.
type Ring struct {
	o      RingOptions
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	segs     []segment
	w, h     int
	tw, th   int
	watch    []tiny // the watched stream, at = seconds since 1970
	known    bool
	gap      float64
	measured time.Time // when the gap was last measured, or last tried
	st       Stats
	restarts int64
	lastErr  string
	// mute is set once ffmpeg could not write this camera's kind of sound.
	mute bool

	// link and cutting replace os.Link and do nothing: for tests of Cut.
	link    func(old, new string) error
	cutting func()
}

func epoch(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

// OpenRing starts copying the stream. It does not wait for the camera: until
// the first files are on disk, pictures simply stay as they were.
func OpenRing(ctx context.Context, o RingOptions) (*Ring, error) {
	if o.URL == "" {
		return nil, errors.New("the large stream has no address")
	}
	if o.Dir == "" {
		return nil, errors.New("the large stream has no folder to be kept in")
	}
	if o.Options.MatchSeconds <= 0 {
		o.Options.MatchSeconds = 15
	}
	if o.Options.MaxSpread <= 0 {
		// Frames are stamped as they arrive, in bursts: the answers lie
		// further apart than between two recordings.
		o.Options.MaxSpread = 250 * time.Millisecond
	}
	o.Options = o.Options.fixed()
	if o.Keep <= 0 {
		o.Keep = 5 * time.Minute
	}
	if o.Remeasure <= 0 {
		o.Remeasure = 10 * time.Minute
	}
	if o.Wait <= 0 {
		o.Wait = 4 * time.Second
	}
	if o.Transport == "" {
		o.Transport = "tcp"
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = time.Second
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = max(30*time.Second, o.BackoffMin)
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("the folder %s for the large stream could not be made: %v", o.Dir, err)
	}
	clean(o.Dir)
	cctx, cancel := context.WithCancel(ctx)
	r := &Ring{o: o, cancel: cancel, done: make(chan struct{})}
	go r.supervise(cctx)
	return r, nil
}

// clean removes the files a Ring writes, and nothing else, from dir.
func clean(dir string) {
	for _, pattern := range []string{"seg-*.mkv", "list-*.csv"} {
		old, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, p := range old {
			os.Remove(p)
		}
	}
	cuts, _ := filepath.Glob(filepath.Join(dir, "cut-*"))
	for _, p := range cuts {
		os.RemoveAll(p)
	}
}

// Close stops the copying and removes the files.
func (r *Ring) Close() {
	r.cancel()
	<-r.done
	clean(r.o.Dir)
}

// Size is the size of the large stream's pictures, 0 until it is known.
func (r *Ring) Size() (w, h int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.w, r.h
}

// Stats returns the counters, how many times ffmpeg had to be started again
// and the last reason (the camera's password hidden).
func (r *Ring) Stats() (st Stats, restarts int64, lastErr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st, r.restarts, r.lastErr
}

// Gap is the measured gap between the streams (the large stream's clock
// stamp minus the watched frame's, for the same moment), and whether it is
// known yet.
func (r *Ring) Gap() (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Duration(r.gap * float64(time.Second)), r.known
}

// wantSound says whether the next copy should keep the sound.
func (r *Ring) wantSound() bool {
	if r.o.Sound == nil || !r.o.Sound() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.mute
}

func (r *Ring) args(session int, sound bool) (args []string, list string) {
	list = filepath.Join(r.o.Dir, fmt.Sprintf("list-%04d.csv", session))
	// The wall clock is stamped on every packet as it arrives and kept
	// (-copyts), so each file says when its frames came in. With such stamps
	// the segment muxer starts a new file at every key frame.
	args = []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-rtsp_transport", r.o.Transport, "-timeout", "10000000",
		"-use_wallclock_as_timestamps", "1", "-i", r.o.URL, "-map", "0:v:0"}
	if sound {
		// -copyinkf:a: some cameras send AAC with no packet marked as a key
		// packet, and ffmpeg, when copying, drops a stream's packets until one
		// is. Without this their sound track would be empty.
		args = append(args, "-map", "0:a:0?", "-copyinkf:a")
	}
	return append(args, "-c", "copy", "-copyts",
		"-f", "segment", "-segment_time", "2", "-segment_format", "matroska", "-segment_format_options", "flush_packets=1",
		"-segment_list", list, "-segment_list_type", "csv",
		filepath.Join(r.o.Dir, fmt.Sprintf("seg-%04d-%%06d.mkv", session))), list
}

// supervise runs ffmpeg and runs it again when it stops.
func (r *Ring) supervise(ctx context.Context) {
	defer close(r.done)
	backoff := r.o.BackoffMin
	for session := 0; ctx.Err() == nil; session++ {
		sound := r.wantSound()
		args, list := r.args(session, sound)
		resound := false // stopped to start again with or without sound
		started := time.Now()
		var errText bytes.Buffer
		cmd := exec.CommandContext(ctx, r.o.FFmpeg, args...)
		child.Tie(cmd)
		cmd.Stderr = &errText
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 3 * time.Second
		err := cmd.Start()
		if err == nil {
			stop := make(chan struct{})
			read := make(chan struct{})
			go func() {
				defer close(read)
				var offset int64
				tick := time.NewTicker(200 * time.Millisecond)
				defer tick.Stop()
				for {
					r.readList(ctx, list, &offset)
					if !resound && r.wantSound() != sound {
						resound = true
						cmd.Process.Signal(os.Interrupt) //nolint:errcheck // it has ended already
					}
					select {
					case <-stop:
						r.readList(ctx, list, &offset)
						return
					case <-tick.C:
					}
				}
			}()
			err = cmd.Wait()
			close(stop)
			<-read
		}
		if ctx.Err() != nil {
			return
		}
		if resound {
			continue
		}
		text := strings.TrimSpace(errText.String())
		if err != nil {
			text = strings.TrimSpace(err.Error() + ": " + text)
		}
		text = hide(text, r.o.URL)
		r.mu.Lock()
		if sound && strings.Contains(text, "Could not write header") {
			r.mute = true
			r.o.Log.Warn("this camera's sound cannot be kept; the large stream is kept without it")
		}
		r.restarts++
		r.lastErr = text
		r.mu.Unlock()
		r.o.Log.Warn("the copy of the large stream stopped; it will be started again", "after", time.Since(started).Round(time.Second), "error", text)
		if time.Since(started) > time.Minute {
			backoff = r.o.BackoffMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, r.o.BackoffMax)
	}
}

// hide takes the camera's address, any other address, its host, user name and
// password out of a text from ffmpeg.
func hide(text, address string) string {
	if address == "" {
		return text
	}
	text = strings.ReplaceAll(text, address, "the camera")
	text = anyAddress.ReplaceAllString(text, "the camera")
	// The password and user name as written, and as the URL parser reads them:
	// a program may print either. A name of one or two letters is left, or it
	// would garble every line.
	var secrets []string
	add := func(user, pass string) {
		if len(user) >= 3 {
			secrets = append(secrets, user)
		}
		secrets = append(secrets, pass)
	}
	if i := strings.Index(address, "://"); i >= 0 {
		rest := address[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			user, pass, _ := strings.Cut(rest[:at], ":")
			add(user, pass)
		}
	}
	if u, err := url.Parse(address); err == nil {
		if u.User != nil {
			pass, _ := u.User.Password()
			add(u.User.Username(), pass)
		}
		if host := u.Hostname(); host != "" {
			text = strings.ReplaceAll(text, host, "the camera")
		}
	}
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}

// anyAddress matches scheme://anything up to a space or quote.
var anyAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"']+`)

// readList takes in the lines ffmpeg has added to its list of finished files
// (name,start,end), sizes the stream from the first file, and removes files
// older than Keep.
func (r *Ring) readList(ctx context.Context, list string, offset *int64) {
	data, err := os.ReadFile(list)
	if err != nil || int64(len(data)) <= *offset {
		return
	}
	fresh := data[*offset:]
	end := bytes.LastIndexByte(fresh, '\n')
	if end < 0 {
		return // a line still being written
	}
	*offset += int64(end + 1)
	var added []segment
	for _, line := range strings.Split(string(fresh[:end]), "\n") {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) != 3 {
			continue
		}
		start, err1 := strconv.ParseFloat(f[1], 64)
		stop, err2 := strconv.ParseFloat(f[2], 64)
		path := filepath.Join(r.o.Dir, filepath.Base(f[0]))
		if err1 != nil || err2 != nil || start < clockStarts || stop <= start {
			os.Remove(path)
			continue
		}
		added = append(added, segment{path: path, start: start, end: stop})
	}
	if len(added) == 0 {
		return
	}
	r.mu.Lock()
	sized := r.w > 0
	r.mu.Unlock()
	w, h := 0, 0
	if !sized {
		if w, h, _, err = size(ctx, r.o.FFprobe, added[0].path); err != nil {
			r.o.Log.Warn("the large stream's picture size could not be read", "error", err)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if w > 0 && r.w == 0 {
		r.w, r.h = w, h
		r.o.Log.Info("the large stream is being kept", "size", fmt.Sprintf("%dx%d", w, h), "keeping", r.o.Keep.String())
	}
	r.segs = append(r.segs, added...)
	oldest := r.segs[len(r.segs)-1].end - r.o.Keep.Seconds()
	n := 0
	for n < len(r.segs) && r.segs[n].end < oldest {
		os.Remove(r.segs[n].path)
		n++
	}
	r.segs = r.segs[n:]
}

// Watch is given every frame of the watched stream. It keeps a tiny grey copy
// of the last minute or so, to measure the gap with.
func (r *Ring) Watch(fr *core.Frame) {
	if fr == nil || fr.W <= 0 || fr.H <= 0 {
		return
	}
	r.mu.Lock()
	if r.tw == 0 {
		r.tw, r.th = tinySize(fr.W, fr.H)
	}
	tw, th := r.tw, r.th
	r.mu.Unlock()
	t := tiny{at: epoch(fr.Time), px: shrink(fr.RGB, fr.W, fr.H, tw, th)}
	keep := r.o.MatchSeconds + 2*r.o.Search.Seconds() + r.o.Wait.Seconds() + 30
	r.mu.Lock()
	r.watch = append(r.watch, t)
	n := 0
	for n < len(r.watch) && r.watch[n].at < t.at-keep {
		n++
	}
	if n > 0 {
		r.watch = append(r.watch[:0:0], r.watch[n:]...)
	}
	r.mu.Unlock()
}

// reach waits until the files on disk go at least as far as `at`, for no
// longer than Wait, and reports whether they do.
func (r *Ring) reach(ctx context.Context, at float64) bool {
	deadline := time.Now().Add(r.o.Wait)
	for {
		r.mu.Lock()
		ok := len(r.segs) > 0 && r.segs[len(r.segs)-1].end >= at
		r.mu.Unlock()
		if ok {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil || r.stopped() {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stopped says whether the copying has ended for good: no more files will come.
func (r *Ring) stopped() bool {
	select {
	case <-r.done: // nil in a Ring made without OpenRing: never ready
		return true
	default:
		return false
	}
}

// between is the files that hold any of the stretch a to b. The caller holds
// mu.
func (r *Ring) between(a, b float64) []segment {
	var out []segment
	for _, s := range r.segs {
		if s.end > a && s.start < b {
			out = append(out, s)
		}
	}
	return out
}

// measure works out the gap from the watched pictures of the MatchSeconds up
// to `until`.
func (r *Ring) measure(ctx context.Context, until time.Time) {
	limit := epoch(until)
	r.mu.Lock()
	var watch []tiny
	for _, t := range r.watch {
		if t.at <= limit && t.at >= limit-r.o.MatchSeconds {
			watch = append(watch, t)
		}
	}
	tw, th := r.tw, r.th
	r.mu.Unlock()
	if movedCount(watch) < r.o.MinMatched {
		return // too little moved to go on; try at the next bird
	}
	search := r.o.Search.Seconds()
	a, b := watch[0].at-search-0.5, watch[len(watch)-1].at+search+0.5
	r.reach(ctx, b)
	r.mu.Lock()
	segs := r.between(a, b)
	r.measured = time.Now() // tried: not again for a while, whatever comes of it
	r.mu.Unlock()
	var better []tiny
	for _, s := range segs {
		px, err := greys(ctx, r.o.FFmpeg, s.path, 0, s.end-s.start+1, betterFPS, tw, th)
		if err != nil {
			continue // a file that has just been removed, or a broken one
		}
		better = append(better, timed(px, s.start, betterFPS)...)
	}
	sort.SliceStable(better, func(i, j int) bool { return better[i].at < better[j].at })
	gap, matched, spread := gapOf(watch, better, search)
	r.mu.Lock()
	defer r.mu.Unlock()
	if matched < r.o.MinMatched || spread > r.o.MaxSpread.Seconds() {
		r.o.Log.Info("the two streams could not be lined up this time", "matched", matched, "spread", fmt.Sprintf("%.2f", spread), "files", len(segs))
		return
	}
	if !r.known || gap-r.gap > 0.1 || r.gap-gap > 0.1 {
		r.o.Log.Info("the two streams are lined up", "gap", fmt.Sprintf("%+.2f s", gap), "matched", matched, "spread", fmt.Sprintf("%.2f", spread))
	}
	r.known, r.gap = true, gap
	r.st.Gaps++
}

// seam is how close to a file's end a moment is handed to the next file. Frames
// arrive up to a tenth of a second apart.
const seam = 0.12

// retryAfter is how soon a failed measurement may be tried again.
const retryAfter = 20 * time.Second

// Improve swaps each of a finished bird's pictures for one cut from the large
// stream at the same moment, and returns how many it swapped. A picture it
// cannot better is left as it was.
func (r *Ring) Improve(ctx context.Context, tr *core.Track) int {
	if tr == nil || len(tr.Shots) == 0 {
		return 0
	}
	r.mu.Lock()
	known, since := r.known, time.Since(r.measured)
	r.mu.Unlock()
	if (known && since > r.o.Remeasure) || (!known && since > retryAfter) {
		r.measure(ctx, tr.End)
	}
	done, refound := 0, 0
	for i := range tr.Shots {
		ok, again := r.improve(ctx, &tr.Shots[i])
		if ok {
			done++
		}
		if again {
			refound++
		}
	}
	r.mu.Lock()
	r.st.Better += int64(done)
	r.st.Refound += int64(refound)
	r.st.Missed += int64(len(tr.Shots) - done)
	r.mu.Unlock()
	return done
}

func (r *Ring) improve(ctx context.Context, s *core.Shot) (ok, refound bool) {
	if s.FrameW <= 0 || s.FrameH <= 0 {
		return false, false
	}
	r.mu.Lock()
	known, gap, w, h := r.known, r.gap, r.w, r.h
	r.mu.Unlock()
	if !known || w <= 0 {
		return false, false
	}
	at := epoch(s.Time) + gap
	if !r.reach(ctx, at) {
		return false, false
	}
	r.mu.Lock()
	// The last file that starts at or before the moment: files overlap by a
	// frame or so, and a frame is best taken from the file it is well inside.
	i := sort.Search(len(r.segs), func(i int) bool { return r.segs[i].start > at })
	var seg segment
	if i > 0 {
		seg = r.segs[i-1]
	}
	// A moment in the last frame-gap of a file may have no frame after it
	// there: the next file's first frame is the one.
	if i > 0 && i < len(r.segs) && at > seg.end-seam {
		seg = r.segs[i]
		at = seg.start
	}
	r.mu.Unlock()
	if seg.path == "" || at > seg.end+0.5 {
		return false, false // older than what is kept, or in a hole left by a reconnect
	}
	ok = r.o.take(ctx, seg.path, at-seg.start, w, h, s)
	return ok, ok && s.Second == core.SecondBird
}
