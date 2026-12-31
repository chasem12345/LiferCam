// Package capture turns a camera's RTSP stream (or a recording of one) into
// core.Frames: one ffmpeg process decodes the video once and hands over every
// frame in two sizes, the full picture for cropping and the 640x640 picture
// the bird finder looks at. Reading the stream here, in one place, keeps the
// rest of LiferCam free of video details and lets it run the same way on a
// live camera and on a recording.
package capture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/child"
	"lifercam/internal/core"
)

// Options says what to read and how.
type Options struct {
	// Camera is a name copied into every frame.
	Camera string
	// URL is a live rtsp:// stream. File is a recording to replay. Give
	// exactly one of them.
	URL  string
	File string

	// FPS is how many frames a second are handed out (default 5).
	FPS float64
	// MaxWidth shrinks the full frame to this width when the camera is
	// wider (height in proportion, both made even). 0 keeps the camera's
	// own size.
	MaxWidth int
	// Window is the part of the picture the finder picture is made from, cut
	// from the camera's own pixels; the zero value is the whole of it. The full
	// frame is handed out whole either way. It should have passed
	// config.CheckWindow.
	Window core.Window
	// Windows, when it is not empty, takes the place of Window: one finder
	// picture is made for each, at most core.MaxWindows of them.
	Windows []core.Window
	// Realtime (File only) replays at the recording's own speed, dropping
	// the oldest waiting frame when the consumer is slow, as a live camera
	// would. When false the replay waits for the consumer and never drops,
	// so every run gives the same frames: what tests and tuning use.
	Realtime bool
	// Start (File only) is the time of frame 0; zero means the file's
	// modified time.
	Start time.Time
	// Transport is the RTSP transport, "tcp" (default) or "udp".
	Transport string
	// FFmpeg and FFprobe are the program paths (default "ffmpeg", "ffprobe").
	FFmpeg, FFprobe string
	// Buffer is how many frames may wait in the channel (default 4).
	Buffer int
	// HWAccel, when set, is passed to ffmpeg as -hwaccel (for example
	// "cuda" or "vaapi"). Empty means software decoding.
	HWAccel string
	// Sound, when set, is given the camera's sound from the same ffmpeg that
	// reads the pictures, so the camera is asked for its stream once and not
	// twice: see SoundSink.
	Sound SoundSink

	// StallTimeout is how long a live camera may send nothing before ffmpeg
	// is restarted (default 10 s). BackoffMin and BackoffMax bound the wait
	// between restarts (default 1 s and 30 s). They exist mainly so tests
	// need not wait for the real values.
	StallTimeout time.Duration
	BackoffMin   time.Duration
	BackoffMax   time.Duration
}

// SoundSink takes the camera's sound, 32 kHz mono 16-bit little-endian PCM,
// while the Source runs.
type SoundSink interface {
	// Wanted says whether the sound is wanted now. It is asked before every
	// start of ffmpeg, and again while a live camera is read without sound.
	Wanted() bool
	// Run is told that an ffmpeg with sound is starting and returns where its
	// sound goes. Write must never wait: ffmpeg would stop sending pictures.
	// Close says that this ffmpeg has ended.
	Run() io.WriteCloser
	// NoSound says that the camera has no sound track.
	NoSound()
	// Alone says that the pictures only come without the sound: whoever wants
	// the sound has to open the camera for it separately.
	Alone()
}

// blindRuns is how many starts in a row with sound may give no picture before
// ffmpeg is tried without it. Pictures matter more than sound.
const blindRuns = 2

// errSoundWanted ends a run that has no sound when the sound is now wanted.
var errSoundWanted = errors.New("the sound is wanted now")

// Stats is a snapshot of how a Source is doing.
type Stats struct {
	Delivered int64     // frames put on the channel
	Dropped   int64     // queued frames thrown away because the consumer was slow
	Restarts  int64     // times ffmpeg was started again after a failure
	LastError string    // the last failure, with the camera password hidden
	LastFrame time.Time // when the last frame was read
	Rate      float64   // frames a second delivered lately
}

// Source is a running capture. Frames arrive on Frames until the input ends,
// Close is called or the context is cancelled.
type Source struct {
	o      Options
	live   bool
	cancel context.CancelFunc
	out    chan *core.Frame
	done   chan struct{}

	fullPool, detPool *pool

	mu        sync.Mutex
	w, h      int
	err       error
	stats     Stats
	rateEWMA  float64 // seconds between deliveries
	lastQueue time.Time

	nextIndex int64 // frames made so far, across restarts; atomic
	closeOnce sync.Once
}

// Open probes the input and starts reading it. It returns an error when the
// input cannot be reached or read, and does not retry: a camera that is down
// at start-up is a configuration problem to show the user. Once frames have
// flowed, a live source reconnects by itself.
func Open(ctx context.Context, o Options) (*Source, error) {
	if (o.URL == "") == (o.File == "") {
		return nil, errors.New("capture: give exactly one of URL (a live camera) and File (a recording)")
	}
	if o.FPS <= 0 {
		o.FPS = 5
	}
	if o.Transport == "" {
		o.Transport = "tcp"
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.FFprobe == "" {
		o.FFprobe = "ffprobe"
	}
	if o.Buffer <= 0 {
		o.Buffer = 4
	}
	if o.StallTimeout <= 0 {
		o.StallTimeout = 10 * time.Second
	}
	if o.BackoffMin <= 0 {
		o.BackoffMin = time.Second
	}
	if o.BackoffMax < o.BackoffMin {
		o.BackoffMax = max(30*time.Second, o.BackoffMin)
	}
	live := o.URL != ""
	if !live {
		abs, err := filepath.Abs(o.File)
		if err != nil {
			return nil, fmt.Errorf("capture: bad file path: %v", err)
		}
		o.File = abs
		st, err := os.Stat(o.File)
		if err != nil {
			return nil, fmt.Errorf("could not read the recording %s: %v", o.File, err)
		}
		if o.Start.IsZero() {
			o.Start = st.ModTime()
		}
	}

	info, err := probe(ctx, &o, o.input(), live)
	if err != nil {
		return nil, err
	}

	cctx, cancel := context.WithCancel(ctx)
	s := &Source{
		o:        o,
		live:     live,
		cancel:   cancel,
		out:      make(chan *core.Frame, o.Buffer),
		done:     make(chan struct{}),
		fullPool: newPool(o.Buffer + 5),
		detPool:  newPool(o.Buffer + 5),
	}
	g := o.geometry(info.Width, info.Height)
	s.w, s.h = g.w, g.h
	go s.supervise(cctx, g, info.Sound)
	return s, nil
}

func (o *Options) input() string {
	if o.URL != "" {
		return o.URL
	}
	return o.File
}

// Frames is the channel of frames. It is closed when the source ends.
func (s *Source) Frames() <-chan *core.Frame { return s.out }

// Size is the size of the full frames now being produced.
func (s *Source) Size() (w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w, s.h
}

// Err says why the channel closed: nil for the end of a recording, for Close
// and for a cancelled context. It is only meaningful once the channel is
// closed.
func (s *Source) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Stats returns a snapshot of the counters.
func (s *Source) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	if s.rateEWMA > 0 {
		st.Rate = 1 / s.rateEWMA
	}
	return st
}

// Close stops ffmpeg, waits for every goroutine to finish, closes the
// channel and releases the frames still waiting in it. It is safe to call
// more than once.
func (s *Source) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		<-s.done
		s.drain()
	})
	return nil
}

// drain releases every frame still waiting in the channel.
func (s *Source) drain() {
	for {
		select {
		case f, ok := <-s.out:
			if !ok {
				return
			}
			f.Release()
		default:
			return
		}
	}
}

// geom is how one camera size maps onto the two pictures.
type geom struct {
	w, h   int     // the full frame as handed out (after MaxWidth)
	dw, dh int     // the part of the finder picture the frame covers
	scale  float64 // finder pixels per full-frame pixel
	// With a window, the finder picture is cut from the camera's own picture,
	// before any shrinking to MaxWidth: cx, cy, cw, ch is that crop in the
	// camera's pixels, all even (cw 0 means no window), and offX, offY is its
	// top left in full-frame pixels. scale stays finder pixels per full-frame
	// pixel.
	cx, cy, cw, ch int
	offX, offY     float64
	// With several windows the fields above from dw on are the first one's and
	// more[:extra] holds the others'. An array, so that a geom can be compared.
	extra int
	more  [core.MaxWindows - 1]cut
}

// cut is one window's part of a geom; its fields mean what geom's do.
type cut struct {
	dw, dh         int
	scale          float64
	cx, cy, cw, ch int
	offX, offY     float64
}

func (g geom) first() cut {
	return cut{dw: g.dw, dh: g.dh, scale: g.scale, cx: g.cx, cy: g.cy, cw: g.cw, ch: g.ch, offX: g.offX, offY: g.offY}
}

// geometry is the picture sizes for a camera of this size.
func (o *Options) geometry(camW, camH int) geom {
	windows := o.Windows
	if len(windows) == 0 {
		windows = []core.Window{o.Window}
	}
	plain := geometry(camW, camH, o.MaxWidth)
	g := plain
	for _, w := range windows[:min(len(windows), core.MaxWindows)] {
		switch one := plain.windowed(w, camW, camH); {
		case one.cw == 0: // nothing to cut
		case g.cw == 0:
			g = one
		default:
			g.more[g.extra] = one.first()
			g.extra++
		}
	}
	return g
}

// geometry works out the picture sizes. The full frame is the camera's own
// size, or MaxWidth wide (even) with the height in proportion (even) when the
// camera is wider than that. The finder picture holds the full frame shrunk
// by scale = DetSize / (longer side), so the longer side is exactly DetSize;
// the other side is round(side*scale). Scale is exact for the longer side and
// within half a finder pixel on the other, so a box in finder pixels divided
// by Scale lands within one full-frame pixel (plus 0.5/Scale) of the truth.
func geometry(camW, camH, maxW int) geom {
	w, h := camW, camH
	if maxW > 0 && maxW < camW {
		w = max(maxW&^1, 2)
		h = max(int(math.Round(float64(camH)*float64(w)/float64(camW)))&^1, 2)
	}
	scale := float64(core.DetSize) / float64(max(w, h))
	dw := min(max(int(math.Round(float64(w)*scale)), 1), core.DetSize)
	dh := min(max(int(math.Round(float64(h)*scale)), 1), core.DetSize)
	return geom{w: w, h: h, dw: dw, dh: dh, scale: scale}
}

// windowed makes the finder picture hold only the window of the camera's
// picture (camW x camH), its longer side exactly DetSize. It is cut from the
// camera's own pixels, so a camera whose frames are shrunk to MaxWidth still
// gives the finder the detail it has inside the window. The crop's edges are
// moved to even pixel numbers, which a crop of subsampled video needs. The
// sizes and the offset are worked out in full-frame pixels, so a box in finder
// pixels divided by scale and moved by the offset lands as closely as without
// a window.
func (g geom) windowed(win core.Window, camW, camH int) geom {
	if win.Whole() {
		return g
	}
	even := func(share float64, side int) int {
		return min(max(int(math.Round(share*float64(side))), 0), side) &^ 1
	}
	x0, x1 := even(win.X0, camW), even(win.X1, camW)
	y0, y1 := even(win.Y0, camH), even(win.Y1, camH)
	if x1-x0 < 2 || y1-y0 < 2 {
		return g // a picture of a few pixels: nothing to crop
	}
	g.cx, g.cy, g.cw, g.ch = x0, y0, x1-x0, y1-y0
	// Full-frame pixels in one camera pixel.
	perX, perY := float64(g.w)/float64(camW), float64(g.h)/float64(camH)
	fullW, fullH := float64(g.cw)*perX, float64(g.ch)*perY
	g.offX, g.offY = float64(g.cx)*perX, float64(g.cy)*perY
	g.scale = float64(core.DetSize) / max(fullW, fullH)
	g.dw = min(max(int(math.Round(fullW*g.scale)), 1), core.DetSize)
	g.dh = min(max(int(math.Round(fullH*g.scale)), 1), core.DetSize)
	return g
}

// filter is the ffmpeg filter graph: pick the frame rate, shrink, then split
// into the full picture and the finder picture. With a window the order is
// different: split first, and crop the window before anything is shrunk. With
// several windows each gets a finder picture of its own, and they are stacked
// into one, the first at the top, so there is still one read a frame.
// The finder picture is turned into blue-green-red BEFORE it is padded, so the
// pad colour is written as plain bytes and comes out exactly DetPad in all
// three channels (padding in a YUV format and converting afterwards would be
// off by one or two).
func (o *Options) filter(g geom) string {
	pad := fmt.Sprintf("0x%02x%02x%02x", core.DetPad, core.DetPad, core.DetPad)
	fps := strconv.FormatFloat(o.FPS, 'f', -1, 64)
	// One window's finder picture, from the camera's own pixels.
	window := func(c cut) string {
		how := "area"
		if max(c.dw, c.dh) > max(c.cw, c.ch) {
			how = "bicubic" // enlarging: area would only repeat pixels
		}
		return fmt.Sprintf("crop=%d:%d:%d:%d,scale=%d:%d:flags=%s,format=bgr24,pad=%d:%d:0:0:color=%s",
			c.cw, c.ch, c.cx, c.cy, c.dw, c.dh, how, core.DetSize, core.DetSize, pad)
	}
	if g.extra > 0 {
		cuts := append([]cut{g.first()}, g.more[:g.extra]...)
		var split, each, stack strings.Builder
		for i, c := range cuts {
			fmt.Fprintf(&split, "[b%d]", i)
			fmt.Fprintf(&each, ";[b%d]%s[v%d]", i, window(c), i)
			fmt.Fprintf(&stack, "[v%d]", i)
		}
		return fmt.Sprintf("[0:v:0]fps=%s,split=%d[a]%s;[a]scale=%d:%d:flags=area[full]%s;%svstack=inputs=%d[det]",
			fps, len(cuts)+1, split.String(), g.w, g.h, each.String(), stack.String(), len(cuts))
	}
	if g.cw > 0 {
		// Split first: the full picture is shrunk as ever (a no-op when the
		// camera is not wider than MaxWidth) and the window is cut from the
		// camera's own pixels.
		return fmt.Sprintf("[0:v:0]fps=%s,split=2[a][b];[a]scale=%d:%d:flags=area[full];[b]%s[det]",
			fps, g.w, g.h, window(g.first()))
	}
	return fmt.Sprintf("[0:v:0]fps=%s,scale=%d:%d:flags=area,split=2[full][d];"+
		"[d]scale=%d:%d:flags=area,format=bgr24,pad=%d:%d:0:0:color=%s[det]",
		fps, g.w, g.h, g.dw, g.dh, core.DetSize, core.DetSize, pad)
}

// args builds the ffmpeg command line. The two raw streams go to pipe:3 (full
// frame, rgb24) and pipe:4 (finder picture or stacked pictures, bgr24), and with sound the first
// sound track goes to pipe:5 as docs/sound.md says. Sound is asked for only
// when the camera was seen to have a track: the "?" lets a track that has
// gone since be left out, but ffmpeg refuses an output with nothing in it, so
// that start fails and the next one looks again. -fps_mode passthrough
// stops ffmpeg from duplicating or dropping frames after the fps filter has
// already chosen them, so both pipes carry the same frames in the same order.
func (o *Options) args(g geom, sound bool) []string {
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "warning"}
	if o.HWAccel != "" {
		a = append(a, "-hwaccel", o.HWAccel)
	}
	if o.URL != "" {
		a = append(a, "-rtsp_transport", o.Transport, "-timeout", "10000000")
	} else if o.Realtime {
		a = append(a, "-re")
	}
	a = append(a, "-i", o.input(), "-an", "-filter_complex", o.filter(g),
		"-map", "[full]", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:3",
		"-map", "[det]", "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "bgr24", "pipe:4")
	if sound {
		a = append(a, "-map", "0:a:0?", "-vn",
			"-af", "aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono",
			"-f", "s16le", "-flush_packets", "1", "pipe:5")
	}
	return a
}

// supervise runs ffmpeg, and for a live camera runs it again when it stops.
func (s *Source) supervise(ctx context.Context, g geom, hasSound bool) {
	defer close(s.done)
	defer close(s.out)
	backoff := s.o.BackoffMin
	first := true
	blind := 0 // starts in a row with sound that gave no picture
	for {
		if !first {
			// A fresh look at the camera: its size may have changed.
			info, err := probe(ctx, &s.o, s.o.input(), s.live)
			if err != nil {
				if ctx.Err() != nil {
					break
				}
				s.noteFailure(err)
				if !s.sleep(ctx, backoff) {
					break
				}
				backoff = min(backoff*2, s.o.BackoffMax)
				continue
			}
			g, hasSound = s.o.geometry(info.Width, info.Height), info.Sound
			s.mu.Lock()
			s.w, s.h = g.w, g.h
			s.mu.Unlock()
		}
		first = false
		before := atomic.LoadInt64(&s.nextIndex)
		var run soundRun
		if sink := s.o.Sound; sink != nil {
			switch {
			case !hasSound:
				sink.NoSound()
			case blind >= blindRuns:
				run.alone = true // said once a picture has come without it
			case sink.Wanted():
				run.ask = true
			default:
				run.watch = s.live
			}
		}
		err := s.runOnce(ctx, g, run)
		if ctx.Err() != nil {
			break
		}
		got := atomic.LoadInt64(&s.nextIndex) > before
		switch {
		case run.ask && got:
			blind = 0
		case run.ask:
			blind++
		case run.alone && !got:
			blind = 0 // no picture without sound either: the sound was not why
		case run.alone:
			// A camera that was only flaky may have looked like this too: the
			// next start tries the sound once more.
			blind = blindRuns - 1
		}
		if errors.Is(err, errSoundWanted) {
			continue
		}
		if !s.live {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return
		}
		if err == nil {
			err = errors.New("ffmpeg stopped sending video")
		}
		s.noteFailure(err)
		if atomic.LoadInt64(&s.nextIndex) > before {
			backoff = s.o.BackoffMin
		}
		if !s.sleep(ctx, backoff) {
			break
		}
		backoff = min(backoff*2, s.o.BackoffMax)
	}
	// Cancelled: nobody is going to want what is still queued.
	s.drain()
}

// soundRun is what one start of ffmpeg does about the sound.
type soundRun struct {
	ask   bool // decode it and hand it to the sink
	watch bool // it has sound that nobody wants: end the run once somebody does
	alone bool // leave it out, and say so once a picture has come
}

// noteFailure counts a restart and remembers why.
func (s *Source) noteFailure(err error) {
	s.mu.Lock()
	s.stats.Restarts++
	s.stats.LastError = scrub(err.Error(), s.o.URL)
	s.mu.Unlock()
}

// sleep waits d or until ctx ends; it reports whether the wait finished.
func (s *Source) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// piece is one picture read from a pipe.
type piece struct {
	buf []byte
	t   time.Time // when the read finished
}

// runState is what the goroutines of one ffmpeg run share.
type runState struct {
	lastActive atomic.Int64 // unix nanoseconds of the last bytes read
	waiting    atomic.Int32 // readers waiting for a free buffer (not the camera's fault)
	stalled    atomic.Bool
	truncated  atomic.Bool
	relisten   atomic.Bool // ended to start again with the sound
}

// runOnce starts ffmpeg and passes frames on until it ends, stalls or ctx is
// cancelled. It returns nil only for a clean end of input.
func (s *Source) runOnce(ctx context.Context, g geom, run soundRun) error {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	fullR, fullW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("could not make a pipe for the full frames: %v", err)
	}
	detR, detW, err := os.Pipe()
	if err != nil {
		fullR.Close()
		fullW.Close()
		return fmt.Errorf("could not make a pipe for the finder pictures: %v", err)
	}
	var soundR, soundW *os.File
	if run.ask {
		if soundR, soundW, err = os.Pipe(); err != nil {
			fullR.Close()
			fullW.Close()
			detR.Close()
			detW.Close()
			return fmt.Errorf("could not make a pipe for the sound: %v", err)
		}
	}
	cmd := exec.Command(s.o.FFmpeg, s.o.args(g, run.ask)...)
	child.Tie(cmd)
	cmd.ExtraFiles = []*os.File{fullW, detW}
	if run.ask {
		cmd.ExtraFiles = append(cmd.ExtraFiles, soundW)
	}
	errTail := &tailBuffer{max: 4096}
	cmd.Stderr = errTail
	if err := cmd.Start(); err != nil {
		fullR.Close()
		fullW.Close()
		detR.Close()
		detW.Close()
		if run.ask {
			soundR.Close()
			soundW.Close()
		}
		return fmt.Errorf("could not start ffmpeg (%s): %v", s.o.FFmpeg, scrub(err.Error(), s.o.URL))
	}
	// Only ffmpeg may hold the write ends, so that its exit gives the readers EOF.
	fullW.Close()
	detW.Close()
	// The sound is drained by a goroutine of its own whatever becomes of the
	// pictures, and the sink never waits, so ffmpeg is never held up by it.
	var heard chan struct{}
	if run.ask {
		soundW.Close()
		heard = make(chan struct{})
		to := s.o.Sound.Run()
		go func() {
			defer close(heard)
			defer to.Close()
			drainSound(soundR, to)
		}()
	}

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	rs := &runState{}
	rs.lastActive.Store(time.Now().UnixNano())

	var wg sync.WaitGroup
	// Killer: when the run is cancelled, ffmpeg goes.
	killed := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-rctx.Done():
			cmd.Process.Kill()
		case <-killed:
		}
	}()

	fullCh := make(chan piece, 2)
	detCh := make(chan piece, 2)
	fullSize := g.w * g.h * 3
	detSize := core.DetSize * core.DetSize * 3 * (1 + g.extra)
	wg.Add(2)
	go func() { defer wg.Done(); readPipe(rctx, fullR, fullSize, s.fullPool, fullCh, rs) }()
	go func() { defer wg.Done(); readPipe(rctx, detR, detSize, s.detPool, detCh, rs) }()

	if s.live {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.watchdog(rctx, rs, cancel)
		}()
	}

	if run.watch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-rctx.Done():
					return
				case <-t.C:
					if s.o.Sound.Wanted() {
						rs.relisten.Store(true)
						cancel()
						return
					}
				}
			}
		}()
	}

	var picture func() // called at the first frame
	if run.alone {
		picture = s.o.Sound.Alone
	}
	pairErr := s.pair(rctx, g, fullCh, detCh, picture)

	// The readers are finished (or the run was cancelled). Let ffmpeg end by
	// itself if it is about to, otherwise stop it.
	var werr error
	select {
	case werr = <-waitCh:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		werr = <-waitCh
	case <-rctx.Done():
		werr = <-waitCh
	}
	close(killed)
	cancel()
	fullR.Close()
	detR.Close()
	wg.Wait()
	if heard != nil {
		// ffmpeg has ended, so what is left in the pipe is read at once.
		select {
		case <-heard:
		case <-time.After(time.Second):
		}
		soundR.Close()
		<-heard
	}

	switch {
	case ctx.Err() != nil:
		return nil
	case rs.relisten.Load():
		return errSoundWanted
	case rs.stalled.Load():
		return fmt.Errorf("no video from the camera for %s", s.o.StallTimeout)
	case pairErr != nil:
		return pairErr
	case werr != nil:
		return fmt.Errorf("ffmpeg stopped: %v: %s", werr, strings.TrimSpace(scrub(errTail.String(), s.o.URL)))
	case rs.truncated.Load():
		return errors.New("ffmpeg ended in the middle of a frame")
	}
	if txt := strings.TrimSpace(errTail.String()); txt != "" && s.live {
		// A clean exit with something to say: keep it as the reason.
		return fmt.Errorf("ffmpeg stopped: %s", scrub(txt, s.o.URL))
	}
	return nil
}

// watchdog cancels the run when a live camera has sent nothing for too long.
func (s *Source) watchdog(ctx context.Context, rs *runState, cancel context.CancelFunc) {
	tick := min(max(s.o.StallTimeout/10, 10*time.Millisecond), time.Second)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if rs.waiting.Load() > 0 {
				// We are the ones holding things up; ffmpeg is not at fault.
				rs.lastActive.Store(time.Now().UnixNano())
				continue
			}
			idle := time.Since(time.Unix(0, rs.lastActive.Load()))
			if idle > s.o.StallTimeout {
				rs.stalled.Store(true)
				cancel()
				return
			}
		}
	}
}

// readPipe reads whole pictures of size bytes from r into pooled buffers and
// sends them on ch, which it closes at the end.
func readPipe(ctx context.Context, r io.Reader, size int, p *pool, ch chan<- piece, rs *runState) {
	defer close(ch)
	for {
		rs.waiting.Add(1)
		buf, ok := p.get(ctx, size)
		rs.waiting.Add(-1)
		if !ok {
			return
		}
		if _, err := io.ReadFull(r, buf); err != nil {
			p.put(buf)
			if err == io.ErrUnexpectedEOF {
				rs.truncated.Store(true)
			}
			return
		}
		now := time.Now()
		rs.lastActive.Store(now.UnixNano())
		select {
		case ch <- piece{buf: buf, t: now}:
		case <-ctx.Done():
			p.put(buf)
			return
		}
	}
}

// pair joins picture N of the full stream with picture N of the finder
// stream into a Frame and queues it.
func (s *Source) pair(ctx context.Context, g geom, fullCh, detCh <-chan piece, picture func()) error {
	for {
		a, okA := <-fullCh
		b, okB := <-detCh
		if !okA || !okB {
			if okA {
				s.fullPool.put(a.buf)
			}
			if okB {
				s.detPool.put(b.buf)
			}
			if okA != okB && ctx.Err() == nil {
				return errors.New("the full and finder picture streams ended at different frames")
			}
			// Drain what a cancelled run left behind.
			for p := range fullCh {
				s.fullPool.put(p.buf)
			}
			for p := range detCh {
				s.detPool.put(p.buf)
			}
			return nil
		}
		if picture != nil {
			picture()
			picture = nil
		}
		idx := atomic.AddInt64(&s.nextIndex, 1) - 1
		const detBytes = core.DetSize * core.DetSize * 3 // one finder picture
		f := &core.Frame{
			Camera: s.o.Camera,
			Index:  idx,
			W:      g.w, H: g.h, RGB: a.buf,
			Det:   b.buf[:detBytes:detBytes],
			Scale: g.scale,
		}
		for i, c := range g.more[:g.extra] {
			from := (i + 1) * detBytes
			f.More = append(f.More, core.View{Det: b.buf[from : from+detBytes : from+detBytes],
				Scale: c.scale, OffX: c.offX, OffY: c.offY, ViewW: c.dw, ViewH: c.dh})
		}
		if g.cw > 0 {
			f.OffX, f.OffY, f.ViewW, f.ViewH = g.offX, g.offY, g.dw, g.dh
		}
		if s.live {
			f.Time = a.t
		} else {
			f.Time = s.o.Start.Add(time.Duration(math.Round(float64(idx) * 1e9 / s.o.FPS)))
		}
		rgb, det := a.buf, b.buf
		f.SetRelease(func() {
			s.fullPool.put(rgb)
			s.detPool.put(det)
		})
		if !s.queue(ctx, f, a.t) {
			return nil
		}
	}
}

// queue puts a frame on the channel. A replay that is not Realtime waits for
// room; everything else drops the oldest waiting frame instead, so ffmpeg is
// never held up for long. It reports false when the run was cancelled.
func (s *Source) queue(ctx context.Context, f *core.Frame, read time.Time) bool {
	if !s.live && !s.o.Realtime {
		select {
		case s.out <- f:
		case <-ctx.Done():
			f.Release()
			return false
		}
		s.noteDelivered(read, 0)
		return true
	}
	dropped := int64(0)
	for {
		select {
		case s.out <- f:
			s.noteDelivered(read, dropped)
			return true
		default:
		}
		select {
		case old := <-s.out:
			old.Release()
			dropped++
		default:
		}
		if ctx.Err() != nil {
			f.Release()
			s.noteDelivered(read, dropped)
			return false
		}
	}
}

// noteDelivered updates the counters after a frame was queued.
func (s *Source) noteDelivered(read time.Time, dropped int64) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats.Delivered++
	s.stats.Dropped += dropped
	s.stats.LastFrame = read
	if !s.lastQueue.IsZero() {
		dt := now.Sub(s.lastQueue).Seconds()
		if s.rateEWMA == 0 {
			s.rateEWMA = dt
		} else {
			s.rateEWMA = 0.8*s.rateEWMA + 0.2*dt
		}
	}
	s.lastQueue = now
}

// tailBuffer keeps the last max bytes written to it. ffmpeg's messages go
// here so that an error can say what ffmpeg complained about.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append(t.b[:0], t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// pool hands out byte buffers and never has more than max of them in use at
// once: a reader that wants one while all are out waits, which holds ffmpeg
// back instead of letting memory grow.
type pool struct {
	tokens chan struct{}
	mu     sync.Mutex
	free   [][]byte
	made   int // buffers allocated so far (for tests of the bound)
}

func newPool(max int) *pool { return &pool{tokens: make(chan struct{}, max)} }

// get returns a buffer of exactly n bytes, or false when ctx ends first.
func (p *pool) get(ctx context.Context, n int) ([]byte, bool) {
	select {
	case p.tokens <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.free) > 0 {
		b := p.free[len(p.free)-1]
		p.free = p.free[:len(p.free)-1]
		if cap(b) >= n {
			return b[:n], true
		}
		// Left over from a different camera size: let it go.
	}
	p.made++
	return make([]byte, n), true
}

// put gives a buffer back.
func (p *pool) put(b []byte) {
	if b == nil {
		return
	}
	p.mu.Lock()
	p.free = append(p.free, b)
	p.mu.Unlock()
	<-p.tokens
}
