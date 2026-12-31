// Package live relays a camera's stream to the browser while someone is
// watching: one ffmpeg process copies the picture and the sound, without
// converting either, into a short rolling HLS playlist with fragmented MP4
// segments in a folder of its own.
//
// A relay shares nothing with the watching of the camera but its address: it is
// its own process with its own connection, so it cannot stop or slow the bird
// finder. It starts when the playlist is first asked for, there is at most one
// for each camera and stream however many people watch, and it stops by itself
// when nobody has asked for the playlist for a while.
//
// No error, log line or answer from here holds a camera's address or password.
package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"lifercam/internal/child"
	"lifercam/internal/config"
	"lifercam/internal/store"
)

var (
	// ErrNoCamera is a camera that is not there, or a stream it does not have.
	ErrNoCamera = errors.New("there is no camera or stream of that name")
	// ErrStarting is a relay that has nothing to play yet.
	ErrStarting = errors.New("the live view is starting")
	// ErrNoFile is a file the relay does not hold (any more).
	ErrNoFile = errors.New("there is no such file")
)

const (
	playlistName = "index.m3u8"
	// segmentTarget is shorter than any camera's gap between key frames, so
	// every key frame starts a new segment: as short as a copy can be.
	segmentTarget = "0.5"
	listSize      = "6" // segments in the playlist
	keptAfter     = "3" // segments kept on disk after they leave it, for a slow reader
)

// Options say what to relay and where.
type Options struct {
	// Dir holds a folder for each camera and stream being relayed. What a relay
	// left there before is removed.
	Dir string
	// Cameras is the cameras as the settings list them now.
	Cameras func() []config.Camera
	// State is how a camera is doing, in the box's words. May be nil.
	State func(camera string) string
	// Picture is the newest watched picture of a camera as a JPEG. May be nil.
	Picture func(ctx context.Context, camera string) ([]byte, bool)

	// Idle is how long after the last request for its playlist a relay stops
	// (30 s).
	Idle time.Duration
	// Wait is how long a request for a playlist waits for one to exist (6 s).
	Wait time.Duration
	// BackoffMin and BackoffMax bound the wait before ffmpeg is started again
	// (1 s and 15 s).
	BackoffMin, BackoffMax time.Duration
	// FFmpeg and FFprobe are the program paths (default "ffmpeg", "ffprobe").
	FFmpeg, FFprobe string
	Log             *slog.Logger
}

// kinds is what a camera's stream holds.
type kinds struct{ video, audio string }

// Hub runs the relays.
type Hub struct {
	o    Options
	ctx  context.Context
	stop context.CancelFunc

	mu     sync.Mutex
	relays map[string]*relay // by folder, relative to Dir
	closed bool

	// look and copy stand in for ffprobe and ffmpeg in tests.
	look func(ctx context.Context, url, transport string) (kinds, error)
	copy func(ctx context.Context, args []string) error
}

type relay struct {
	key, url, transport string
	camera              string
	sharp               bool
	cancel              context.CancelFunc
	done                chan struct{}

	// Guarded by Hub.mu.
	asked    time.Time
	stopping bool
}

// New makes a hub. Nothing is started until a playlist is asked for.
func New(o Options) *Hub {
	if o.Idle <= 0 {
		o.Idle = 30 * time.Second
	}
	if o.Wait <= 0 {
		o.Wait = 6 * time.Second
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = time.Second
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = max(15*time.Second, o.BackoffMin)
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.FFprobe == "" {
		o.FFprobe = "ffprobe"
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	// ffmpeg is given whole paths, so a data folder that starts with "-" is
	// never read as an option.
	if abs, err := filepath.Abs(o.Dir); err == nil {
		o.Dir = abs
	}
	h := &Hub{o: o, relays: map[string]*relay{}}
	h.ctx, h.stop = context.WithCancel(context.Background())
	h.look, h.copy = h.ffprobe, h.ffmpeg
	old, _ := filepath.Glob(filepath.Join(o.Dir, "*", "*"))
	for _, dir := range old {
		clean(dir)
	}
	return h
}

// Close stops every relay and empties its folder. No relay starts after it.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	var wait []*relay
	for _, r := range h.relays {
		r.stopping = true
		r.cancel()
		wait = append(wait, r)
	}
	h.mu.Unlock()
	h.stop()
	for _, r := range wait {
		<-r.done
	}
}

// Camera is one camera as the live page shows it.
type Camera struct {
	Name     string
	State    string // the box's words, "" when not known
	HasSharp bool   // it has a large stream as well
}

// Cameras lists the cameras that can be watched.
func (h *Hub) Cameras() []Camera {
	var out []Camera
	for _, c := range h.o.Cameras() {
		out = append(out, Camera{Name: c.Name, State: h.State(c.Name), HasSharp: c.LargeURL != ""})
	}
	return out
}

// State is how a camera is doing, "" when not known.
func (h *Hub) State(camera string) string {
	if h.o.State == nil {
		return ""
	}
	return h.o.State(camera)
}

// Still is the newest watched picture of a camera as a JPEG. ok is false when
// there is no recent one.
func (h *Hub) Still(ctx context.Context, camera string) (jpeg []byte, ok bool, err error) {
	if _, found := h.camera(camera); !found {
		return nil, false, ErrNoCamera
	}
	if h.o.Picture == nil {
		return nil, false, nil
	}
	jpeg, ok = h.o.Picture(ctx, camera)
	return jpeg, ok, nil
}

func (h *Hub) camera(name string) (config.Camera, bool) {
	for _, c := range h.o.Cameras() {
		if c.Name == name {
			return c, true
		}
	}
	return config.Camera{}, false
}

// stream is the relay's folder and address for a camera's small or sharp
// stream.
func (h *Hub) stream(camera string, sharp bool) (key, address string, cam config.Camera, err error) {
	cam, ok := h.camera(camera)
	if !ok {
		return "", "", cam, ErrNoCamera
	}
	name, address := "small", cam.URL
	if sharp {
		name, address = "sharp", cam.LargeURL
	}
	if address == "" {
		return "", "", cam, ErrNoCamera
	}
	return filepath.Join(store.FolderName(cam.Name), name), address, cam, nil
}

// ask returns the camera's relay, starting it if there is none, and notes that
// somebody is watching. A relay that is on its way out, or that copies an
// address the camera no longer has, is waited for first.
func (h *Hub) ask(ctx context.Context, camera string, sharp bool) (*relay, error) {
	for {
		key, address, cam, err := h.stream(camera, sharp)
		if err != nil {
			return nil, err
		}
		h.mu.Lock()
		if h.closed {
			h.mu.Unlock()
			return nil, ErrStarting
		}
		r := h.relays[key]
		if r == nil {
			rctx, cancel := context.WithCancel(h.ctx)
			r = &relay{key: key, url: address, transport: cam.Transport, camera: cam.Name, sharp: sharp,
				cancel: cancel, done: make(chan struct{}), asked: time.Now()}
			if r.transport == "" {
				r.transport = "tcp"
			}
			h.relays[key] = r
			go h.supervise(rctx, r)
		}
		if !r.stopping && r.url == address {
			r.asked = time.Now()
			h.mu.Unlock()
			return r, nil
		}
		r.stopping = true
		r.cancel()
		h.mu.Unlock()
		select {
		case <-r.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Playlist is the camera's playlist, starting its relay if need be, and how long
// ago its newest segment was finished. It waits a few seconds for a first one,
// and then answers ErrStarting.
func (h *Hub) Playlist(ctx context.Context, camera string, sharp bool) (data []byte, age time.Duration, err error) {
	r, err := h.ask(ctx, camera, sharp)
	if err != nil {
		return nil, 0, err
	}
	path := filepath.Join(h.o.Dir, r.key, playlistName)
	deadline := time.After(h.o.Wait)
	for {
		if data, at, ok := readPlaylist(path); ok {
			return data, max(0, time.Since(at)), nil
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-r.done:
			return nil, 0, ErrStarting
		case <-deadline:
			return nil, 0, ErrStarting
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// readPlaylist reads a playlist that lists at least one segment.
func readPlaylist(path string) ([]byte, time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, false
	}
	var b bytes.Buffer
	if _, err := b.ReadFrom(f); err != nil || !bytes.Contains(b.Bytes(), []byte("#EXTINF")) {
		return nil, time.Time{}, false
	}
	return b.Bytes(), st.ModTime(), true
}

// fileName is the only names a relay's init and media segments have.
var fileName = regexp.MustCompile(`^(init-[0-9a-z]+\.mp4|s[0-9a-z]+-[0-9]+\.m4s)$`)

// Open opens an init or media segment of a running relay. It does not start one
// and does not count as watching.
func (h *Hub) Open(camera string, sharp bool, name string) (*os.File, error) {
	key, _, _, err := h.stream(camera, sharp)
	if err != nil {
		return nil, err
	}
	if !fileName.MatchString(name) {
		return nil, ErrNoFile
	}
	// Root refuses every path, symbolic links included, that leaves the folder.
	root, err := os.OpenRoot(filepath.Join(h.o.Dir, key))
	if err != nil {
		return nil, ErrNoFile
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrNoFile
	}
	return f, nil
}

// clean removes the files a relay writes, and nothing else, from dir.
func clean(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		n := strings.TrimSuffix(e.Name(), ".tmp")
		if n == playlistName || fileName.MatchString(n) {
			os.Remove(filepath.Join(dir, e.Name())) //nolint:errcheck // tried again at the next start
		}
	}
}

// args is the ffmpeg command line of one relay. Video and sound are copied as
// the camera sends them. id is in every file name, so that a reader can tell a
// relay that was started again from the one before.
func args(address, transport, dir, id string, k kinds) []string {
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error",
		"-rtsp_transport", transport, "-timeout", "10000000",
		"-analyzeduration", "1000000",
		"-i", address, "-map", "0:v:0"}
	// Only kinds of sound a browser can play: another kind, often G.711, would
	// make the whole stream unplayable.
	if k.audio == "aac" || k.audio == "mp3" || k.audio == "opus" {
		// -copyinkf:a: some cameras send AAC with no packet marked as a key
		// packet, and ffmpeg, when copying, drops a stream's packets until one
		// is. Without this there would be no sound.
		a = append(a, "-map", "0:a:0?", "-copyinkf:a")
	}
	a = append(a, "-c", "copy")
	if k.video == "hevc" {
		a = append(a, "-tag:v", "hvc1") // without it some players show nothing
	}
	return append(a,
		"-f", "hls", "-hls_time", segmentTarget, "-hls_list_size", listSize,
		"-hls_delete_threshold", keptAfter, "-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init-"+id+".mp4",
		// "%" in the folder's path would be read as part of the number.
		"-hls_segment_filename", strings.ReplaceAll(dir, "%", "%%")+string(filepath.Separator)+"s"+id+"-%d.m4s",
		"-hls_flags", "delete_segments+omit_endlist+independent_segments+temp_file",
		filepath.Join(dir, playlistName))
}

// supervise runs ffmpeg, and runs it again when it stops, for as long as
// somebody is watching.
func (h *Hub) supervise(ctx context.Context, r *relay) {
	dir := filepath.Join(h.o.Dir, r.key)
	log := h.o.Log.With("camera", r.camera, "sharp", r.sharp)
	defer func() {
		r.cancel()
		clean(dir)
		h.mu.Lock()
		if h.relays[r.key] == r {
			delete(h.relays, r.key)
		}
		h.mu.Unlock()
		close(r.done)
	}()
	go h.watch(ctx, r)
	log.Info("the live view is started")
	defer log.Info("the live view is stopped")

	backoff := h.o.BackoffMin
	for ctx.Err() == nil {
		started := time.Now()
		err := os.MkdirAll(dir, 0o700)
		var k kinds
		if err == nil {
			clean(dir)
			k, err = h.look(ctx, r.url, r.transport)
		}
		if err == nil {
			id := fmt.Sprintf("%x", time.Now().UnixNano())
			err = h.copy(ctx, args(r.url, r.transport, dir, id, k))
			clean(dir) // a playlist that is no longer written is not served
		}
		if ctx.Err() != nil {
			return
		}
		text := "ffmpeg ended"
		if err != nil {
			text = scrub(err.Error(), r.url)
		}
		log.Warn("the live view stopped; it will be started again", "after", time.Since(started).Round(time.Second), "error", text)
		if time.Since(started) > time.Minute {
			backoff = h.o.BackoffMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, h.o.BackoffMax)
	}
}

// watch ends a relay nobody asks for, and one whose camera was removed or given
// another address.
func (h *Hub) watch(ctx context.Context, r *relay) {
	tick := time.NewTicker(min(time.Second, h.o.Idle/4))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_, address, _, err := h.stream(r.camera, r.sharp)
		h.mu.Lock()
		gone := err != nil || address != r.url || time.Since(r.asked) > h.o.Idle
		if gone {
			r.stopping = true
			r.cancel()
		}
		h.mu.Unlock()
		if gone {
			return
		}
	}
}

// ffprobe asks what the stream holds. The codecs are in the camera's first
// answer, so nothing of the stream itself needs to be read for them.
func (h *Hub) ffprobe(ctx context.Context, address, transport string) (kinds, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.o.FFprobe, "-v", "error", "-rtsp_transport", transport,
		"-analyzeduration", "0", "-probesize", "32768",
		"-show_entries", "stream=codec_type,codec_name", "-of", "compact=p=0", address)
	var out bytes.Buffer
	errText := &tail{}
	cmd.Stdout, cmd.Stderr = &out, errText
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		return kinds{}, fmt.Errorf("the camera cannot be read: %v: %s", err, strings.TrimSpace(errText.String()))
	}
	k := parseKinds(out.String())
	if k.video == "" {
		return k, errors.New("the camera sends no picture")
	}
	return k, nil
}

// parseKinds reads ffprobe's compact list of streams.
func parseKinds(out string) (k kinds) {
	for _, line := range strings.Split(out, "\n") {
		f := map[string]string{}
		for _, kv := range strings.Split(strings.TrimSpace(line), "|") {
			key, v, _ := strings.Cut(kv, "=")
			f[key] = v
		}
		switch {
		case f["codec_type"] == "video" && k.video == "":
			k.video = f["codec_name"]
		case f["codec_type"] == "audio" && k.audio == "":
			k.audio = f["codec_name"]
		}
	}
	return k
}

// ffmpeg runs one copy until it ends or ctx does.
func (h *Hub) ffmpeg(ctx context.Context, args []string) error {
	cmd := exec.CommandContext(ctx, h.o.FFmpeg, args...)
	child.Tie(cmd)
	errText := &tail{}
	cmd.Stderr = errText
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill() // no interrupts on this system
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(errText.String()))
	}
	if text := strings.TrimSpace(errText.String()); text != "" {
		return errors.New(text)
	}
	return nil
}

// tail keeps the end of what a program says: it may run for days.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = append(t.b[:0], t.b[len(t.b)-2048:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b) }

var anyAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"']+`)

// scrub takes the camera's address, host, user name and password out of a text.
func scrub(text, address string) string {
	text = strings.ReplaceAll(text, address, "the camera")
	text = anyAddress.ReplaceAllString(text, "the camera")
	var secrets []string
	if i := strings.Index(address, "://"); i >= 0 {
		rest := address[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			user, pass, _ := strings.Cut(rest[:at], ":")
			secrets = append(secrets, pass, user)
		}
	}
	if u, err := url.Parse(address); err == nil {
		if pass, ok := u.User.Password(); ok {
			secrets = append(secrets, pass)
		}
		secrets = append(secrets, u.User.Username(), u.Hostname())
	}
	for _, s := range secrets {
		if s != "" {
			text = strings.ReplaceAll(text, s, "***")
		}
	}
	return text
}
