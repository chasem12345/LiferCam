// Package box keeps the live cameras running.
//
// A camera that is switched off, behind a wrong address or on a flaky network
// must never end the program, and the cameras must be changeable while it
// runs. The box holds one goroutine a camera. Each one opens the camera's
// frames, feeds them to a pipeline, and when the picture is lost waits and
// tries again, a little longer each time. Apply takes the settings' list of
// cameras and starts, stops or restarts only the ones that differ from what
// is running.
//
// One pipeline lives across reconnects, so a bird (and the visit it is in)
// is not cut by a brief drop of the network. It is rebuilt when the camera's
// settings change, when its bird finder failed, and when the picture has been
// gone so long (Deps.RebuildAfter) that holding visits open would only leave
// them looking unfinished. A rebuilt pipeline numbers its tracks from where
// the camera left off in this run, so nothing already saved is overwritten.
//
// Nothing here ever shows a camera's address, user name or password: Health,
// the log and every error leave them out.
package box

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/capture"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/listen"
	"lifercam/internal/pipeline"
)

// Frames is one open camera: what capture.Source is.
type Frames interface {
	Frames() <-chan *core.Frame
	Stats() capture.Stats
	// Err says why the frames ended; only meaningful once they have.
	Err() error
	Close() error
}

// Large is a camera's large stream, kept for better pictures of the birds: what
// hires.Ring is.
type Large interface {
	pipeline.Better
	Close()
}

// Clips makes video clips of one camera's visits: what clip.Worker is.
type Clips interface {
	// Visit is told of every visit that has closed and been saved. It must not
	// wait.
	Visit(v core.Visit)
	Close()
}

// Ear listens to one camera's sound: what listen.Ear is.
type Ear interface {
	Health() listen.Health
	// Close returns once what was heard has been saved.
	Close()
}

// The states a camera can be in, as Health says them.
const (
	Starting  = "starting"   // trying to open the camera, or waiting for its first picture
	Watching  = "watching"   // pictures are coming in
	NoPicture = "no picture" // the camera does not answer or stopped sending; trying again
	Stopped   = "stopped"    // taken out of the settings, or the program is ending
)

// Deps is everything the box needs from outside, so a test needs no ffmpeg,
// camera or model.
type Deps struct {
	// Open opens a camera's frames (capture.Open). The context ends when the
	// camera is stopped.
	Open func(ctx context.Context, cam config.Camera) (Frames, error)
	// OpenLarge opens the camera's large stream (hires.OpenRing). It may be nil,
	// and may return nil for a camera that has none. When it fails the camera is
	// watched without it.
	OpenLarge func(ctx context.Context, cam config.Camera) (Large, error)
	// Clips makes the clip worker of a camera whose large stream is open. It may
	// be nil, and may return nil. The worker is closed after the camera's last
	// visit and before its large stream.
	Clips func(cam config.Camera, large Large) Clips
	// Listen starts listening to a camera's sound. It may be nil, and may
	// return nil. It must not wait for the camera. hide takes the camera's
	// address and password out of a text. The ear has its own goroutines: what
	// it does never holds up the pictures.
	Listen func(ctx context.Context, cam config.Camera, hide func(string) string) Ear
	// ListenMic is Listen for a microphone of its own (mics.go). It may be nil.
	ListenMic func(ctx context.Context, mic config.Mic, hide func(string) string) Ear
	// Options builds a camera's pipeline settings: the naming bars, the "never
	// recorded here" rule, the regulars. The box fills in the camera's name, the
	// large stream and where its track numbers carry on.
	Options func(cam config.Camera) (pipeline.Options, error)
	// LastTrackID is the highest track number the camera has saved in this run
	// (store.LastTrackID). May be nil.
	LastTrackID func(camera string) (int64, error)

	Finder pipeline.Finder
	Namer  pipeline.Namer
	Sink   pipeline.Sink

	Now func() time.Time // time.Now when nil
	Log *slog.Logger     // slog.Default when nil

	// BackoffMin and BackoffMax bound the wait before a camera is tried again:
	// it starts at BackoffMin and doubles up to BackoffMax (5 s and 60 s).
	BackoffMin, BackoffMax time.Duration
	// HealthyAfter is how long a camera must have sent pictures for the wait to
	// go back to BackoffMin (1 min).
	HealthyAfter time.Duration
	// StaleAfter is how long an open camera may send nothing before it is said
	// to have no picture (15 s).
	StaleAfter time.Duration
	// RebuildAfter is how long the picture may be gone before the pipeline is
	// ended (closing its visits) and built again once the camera is back (2 min).
	RebuildAfter time.Duration
}

// Health is how one camera is doing. It holds no address, user name or
// password.
type Health struct {
	Name  string    `json:"name"`
	State string    `json:"state"`
	Since time.Time `json:"since"` // when it came into this state
	// LastFrame is when the last picture came, zero when none has.
	LastFrame time.Time `json:"lastFrame"`
	// Restarts is how many times the camera had to be opened or reconnected.
	Restarts int64 `json:"restarts"`
	// Dropped is pictures thrown away because the pipeline was behind.
	Dropped int64 `json:"dropped"`
	// Rate is the pictures a second that have been arriving lately, 0 when the
	// camera is not watched.
	Rate float64 `json:"rate"`
	// Line is the pipeline's status line.
	Line string `json:"line"`
	// Failure is the last thing that went wrong, as a few plain words ("" when
	// nothing has).
	Failure string `json:"failure"`
	// Width and Height are the size of the pictures being watched, and
	// LargeWidth and LargeHeight that of the large stream; 0 when not known.
	Width       int `json:"width"`
	Height      int `json:"height"`
	LargeWidth  int `json:"largeWidth"`
	LargeHeight int `json:"largeHeight"`
	// Sound is how listening to the camera is going; nil in a box that does not
	// listen.
	Sound *listen.Health `json:"sound,omitempty"`
}

// sized is a source or a large stream that knows its picture size.
type sized interface{ Size() (w, h int) }

// Box supervises the live cameras.
type Box struct {
	d    Deps
	ctx  context.Context
	stop context.CancelFunc

	// applyMu makes one Apply or Close at a time, waits for stopped cameras
	// included. mu only guards the list and is never held while waiting.
	applyMu sync.Mutex
	mu      sync.RWMutex
	order   []*camera
	mics    []*micEar                // the microphones listened to (mics.go)
	tracks  map[string]*atomic.Int64 // by camera name
	closed  bool
}

// New makes a box with no cameras.
func New(d Deps) *Box {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.BackoffMin <= 0 {
		d.BackoffMin = 5 * time.Second
	}
	if d.BackoffMax < d.BackoffMin {
		d.BackoffMax = max(60*time.Second, d.BackoffMin)
	}
	if d.HealthyAfter <= 0 {
		d.HealthyAfter = time.Minute
	}
	if d.StaleAfter <= 0 {
		d.StaleAfter = 15 * time.Second
	}
	if d.RebuildAfter <= 0 {
		d.RebuildAfter = 2 * time.Minute
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Box{d: d, ctx: ctx, stop: stop}
}

// Apply makes the running cameras the ones in cams: new ones are started, ones
// no longer listed are stopped, and ones whose settings differ are stopped and
// started again. Giving the same list twice does nothing. It is safe to call
// from several goroutines; it returns once every camera it stopped has ended.
func (b *Box) Apply(cams []config.Camera) {
	b.applyMu.Lock()
	defer b.applyMu.Unlock()
	b.mu.RLock()
	closed := b.closed
	b.mu.RUnlock()
	if closed {
		return
	}

	b.mu.RLock()
	running := map[string]*camera{}
	for _, c := range b.order {
		running[c.cfg.Name] = c
	}
	b.mu.RUnlock()

	type plan struct {
		cfg  config.Camera
		keep *camera // the running camera when nothing changed, else nil
	}
	var plans []plan
	var stopping []*camera
	seen := map[string]bool{}
	for _, cfg := range cams {
		if cfg.Name == "" || seen[cfg.Name] {
			b.d.Log.Warn("a camera with no name, or a name used twice, is left out", "camera", cfg.Name)
			continue
		}
		seen[cfg.Name] = true
		old := running[cfg.Name]
		switch {
		case old != nil && old.cfg.SameStreams(cfg):
			plans = append(plans, plan{cfg, old})
			continue
		case old != nil:
			old.stop()
			stopping = append(stopping, old)
			b.d.Log.Info("a camera's settings changed; it is started again", "camera", cfg.Name)
		default:
			b.d.Log.Info("a camera is added", "camera", cfg.Name)
		}
		plans = append(plans, plan{cfg: cfg})
	}
	for name, c := range running {
		if !seen[name] {
			c.stop()
			stopping = append(stopping, c)
			b.d.Log.Info("a camera is removed", "camera", name)
		}
	}
	// An old camera has ended before a new one of its name starts, so two never
	// write the same track numbers.
	for _, c := range stopping {
		<-c.done
	}
	next := make([]*camera, len(plans))
	for i, p := range plans {
		if p.keep != nil {
			next[i] = p.keep
		} else {
			next[i] = b.start(p.cfg, 0, 0)
		}
	}
	b.mu.Lock()
	b.order = next
	b.mu.Unlock()
}

// Refresh starts every running camera again with the settings it has, so that
// a changed naming setting or place is used: Options is asked afresh. Each
// camera's visits are closed first, and its reconnect and dropped counts carry
// on.
func (b *Box) Refresh() {
	b.applyMu.Lock()
	defer b.applyMu.Unlock()
	b.mu.RLock()
	closed := b.closed
	order := append([]*camera(nil), b.order...)
	b.mu.RUnlock()
	if closed {
		return
	}
	for _, c := range order {
		c.stop()
	}
	next := make([]*camera, len(order))
	for i, c := range order {
		<-c.done
		c.mu.Lock()
		restarts, dropped := c.restarts+c.oldRestarts, c.oldDropped
		c.mu.Unlock()
		next[i] = b.start(c.cfg, restarts, dropped)
	}
	b.mu.Lock()
	b.order = next
	b.mu.Unlock()
}

// Close stops every camera, waits for them to end (their open visits are
// closed and saved) and closes their large streams. It is safe to call more
// than once.
func (b *Box) Close() {
	b.applyMu.Lock()
	defer b.applyMu.Unlock()
	b.mu.Lock()
	b.closed = true
	order, mics := b.order, b.mics
	b.mics = nil
	b.mu.Unlock()
	b.stop()
	for _, c := range order {
		<-c.done
	}
	for _, m := range mics {
		m.ear.Close()
	}
}

// Health says how each camera is doing, in the order of the settings.
func (b *Box) Health() []Health {
	b.mu.RLock()
	order := append([]*camera(nil), b.order...)
	b.mu.RUnlock()
	out := make([]Health, 0, len(order))
	for _, c := range order {
		out = append(out, c.health())
	}
	return out
}

// Status is each camera's pipeline figures for the page, in the order of the
// settings. A camera whose pipeline is not running yet has a line that says
// what it is waiting for.
func (b *Box) Status() []pipeline.Status {
	b.mu.RLock()
	order := append([]*camera(nil), b.order...)
	b.mu.RUnlock()
	out := make([]pipeline.Status, 0, len(order))
	for _, c := range order {
		out = append(out, c.status())
	}
	return out
}

// ---- one camera ----

type camera struct {
	b      *Box
	cfg    config.Camera
	log    *slog.Logger
	cancel context.CancelFunc
	done   chan struct{}
	// maxTrack is the highest track number given out by pipelines of the cameras
	// of this name in this run (it outlives the camera, so one started again
	// carries on), counted as the tracks are handed to the sink, so it holds even
	// when a save failed.
	maxTrack *atomic.Int64

	mu          sync.Mutex
	state       string
	since       time.Time
	lastFrame   time.Time
	restarts    int64 // opens that failed and sources that ended
	oldDropped  int64 // from sources that have ended
	oldRestarts int64
	src         Frames
	large       Large
	ear         Ear
	pipe        *pipeline.Camera
	failure     string
	still       stills // the newest picture, for the live page
}

// start runs one camera. restarts and dropped are what an earlier run of the
// same camera had counted.
func (b *Box) start(cfg config.Camera, restarts, dropped int64) *camera {
	ctx, cancel := context.WithCancel(b.ctx)
	b.mu.Lock()
	if b.tracks == nil {
		b.tracks = map[string]*atomic.Int64{}
	}
	if b.tracks[cfg.Name] == nil {
		b.tracks[cfg.Name] = new(atomic.Int64)
	}
	maxTrack := b.tracks[cfg.Name]
	b.mu.Unlock()
	c := &camera{b: b, cfg: cfg, cancel: cancel, done: make(chan struct{}), maxTrack: maxTrack,
		log: b.d.Log.With("camera", cfg.Name), state: Starting, since: b.d.Now(),
		restarts: restarts, oldDropped: dropped}
	go c.run(ctx)
	return c
}

func (c *camera) stop() { c.cancel() }

func (c *camera) setState(s string) {
	if c.state != s {
		c.state, c.since = s, c.b.d.Now()
	}
}

// fail records what went wrong: the class goes to Health, the text (with every
// address and password taken out) to the log. The camera has no picture from
// here on, and that is said in the same step, so nobody reads the failure
// beside a state that is not yet its own.
func (c *camera) fail(class string, err error) {
	c.mu.Lock()
	c.failure = class
	c.restarts++
	c.setState(NoPicture)
	c.mu.Unlock()
	detail := ""
	if err != nil {
		detail = c.scrub(err.Error())
	}
	c.log.Warn("the camera has no picture; trying again later", "why", class, "detail", detail)
}

func (c *camera) health() Health {
	c.mu.Lock()
	h := Health{Name: c.cfg.Name, State: c.state, Since: c.since, LastFrame: c.lastFrame,
		Restarts: c.restarts + c.oldRestarts, Dropped: c.oldDropped, Failure: c.failure}
	src, pipe, large, ear := c.src, c.pipe, c.large, c.ear
	c.mu.Unlock()
	if ear != nil {
		s := ear.Health()
		h.Sound = &s
	}
	if src != nil {
		s := src.Stats()
		h.Restarts += s.Restarts
		h.Dropped += s.Dropped
		if h.State == Watching {
			h.Rate = s.Rate
		}
	}
	if s, ok := src.(sized); ok {
		h.Width, h.Height = s.Size()
	}
	if s, ok := large.(sized); ok {
		h.LargeWidth, h.LargeHeight = s.Size()
	}
	if pipe != nil {
		h.Line = pipe.Status().Line
	}
	return h
}

func (c *camera) status() pipeline.Status {
	c.mu.Lock()
	pipe, src, state := c.pipe, c.src, c.state
	oldDropped, oldRestarts, restarts := c.oldDropped, c.oldRestarts, c.restarts
	c.mu.Unlock()
	var s pipeline.Status
	if pipe != nil {
		s = pipe.Status()
	} else {
		s = pipeline.Status{Camera: c.cfg.Name, Line: "waiting for the camera"}
	}
	dropped, reconnects := oldDropped, oldRestarts+restarts
	if src != nil {
		cs := src.Stats()
		dropped += cs.Dropped
		reconnects += cs.Restarts
	}
	if dropped > 0 || reconnects > 0 {
		s.Line += fmt.Sprintf(" · %d frames dropped, %d reconnects", dropped, reconnects)
	}
	if state == NoPicture {
		s.Line += " · no picture from the camera, trying again"
	}
	return s
}

// scrub takes every address, user name and password of this camera out of
// text from ffmpeg, the network or the system.
func (c *camera) scrub(text string) string { return scrubbed(text, c.cfg.URL, c.cfg.LargeURL) }

// scrubbed is text without those addresses, their parts or any other address.
func scrubbed(text string, addresses ...string) string {
	for _, u := range addresses {
		if u == "" {
			continue
		}
		text = strings.ReplaceAll(text, u, "(address)")
		text = strings.ReplaceAll(text, capture.Redact(u), "(address)")
		for _, secret := range secretsOf(u) {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return anyAddress.ReplaceAllString(text, "(address)")
}

// anyAddress matches scheme://anything up to a space or quote.
var anyAddress = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)

// secretsOf lists the user name and password written in a camera address, both
// as written and as the URL parser decodes them, and the camera's host, so
// they can be hidden wherever they turn up on their own (a failed name lookup
// names the host without the rest of the address).
func secretsOf(raw string) []string {
	var out []string
	add := func(s string) {
		if len(s) >= 3 { // a one-letter name would garble every line
			out = append(out, s)
		}
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.LastIndex(rest, "@"); j >= 0 {
			user, pass, _ := strings.Cut(rest[:j], ":")
			add(user)
			add(pass)
			if pass != "" && len(pass) < 3 {
				out = append(out, pass) // a short password is still a password
			}
		}
	}
	if u, err := url.Parse(raw); err == nil {
		if u.User != nil {
			add(u.User.Username())
			if pass, ok := u.User.Password(); ok {
				add(pass)
			}
		}
		add(u.Hostname())
	}
	return out
}

// classOf turns a failure into a few words about what is wrong, without any of
// its text.
func classOf(err error, fallback string) string {
	switch capture.FailureOf(err) {
	case capture.FailureRefusedLogin:
		return "the camera refused the user name or password"
	case capture.FailureNoStream:
		return "the camera has no stream at that address"
	case capture.FailureNoAnswer:
		return "the camera does not answer"
	}
	return fallback
}

// generation is one pipeline and the channel that feeds it.
type generation struct {
	feed chan *core.Frame
	done chan struct{} // closed when the pipeline's Run has returned
	pipe *pipeline.Camera
	err  error
	saw  bool // frames have been fed to it
	lost bool // the camera has been silent for RebuildAfter
}

// end lets the pipeline finish what it holds (every bird in view is finished,
// every visit closed) and waits for it.
func (g *generation) end() {
	close(g.feed)
	<-g.done
}

type trackCounter struct {
	pipeline.Sink
	max *atomic.Int64
}

func (t trackCounter) Track(tr core.Track, note string) error {
	for {
		cur := t.max.Load()
		if tr.ID <= cur || t.max.CompareAndSwap(cur, tr.ID) {
			break
		}
	}
	return t.Sink.Track(tr, note)
}

// clipSink tells the clip worker of each closed visit, once it is saved.
type clipSink struct {
	pipeline.Sink
	clips Clips
}

func (s clipSink) Visit(v core.Visit, closed bool) error {
	err := s.Sink.Visit(v, closed)
	if err == nil && closed {
		s.clips.Visit(v)
	}
	return err
}

func (c *camera) newGeneration(ctx context.Context, large Large, clips Clips) (*generation, error) {
	d := c.b.d
	var po pipeline.Options
	if d.Options != nil {
		var err error
		if po, err = d.Options(c.cfg); err != nil {
			return nil, fmt.Errorf("the settings for the camera could not be made: %w", err)
		}
	}
	last := c.maxTrack.Load()
	if d.LastTrackID != nil {
		saved, err := d.LastTrackID(c.cfg.Name)
		if err != nil {
			return nil, fmt.Errorf("the camera's earlier sightings could not be counted: %w", err)
		}
		last = max(last, saved)
	}
	po.Camera = c.cfg.Name
	po.AfterTrackID = last
	if large != nil {
		po.Better = large
	}
	g := &generation{feed: make(chan *core.Frame), done: make(chan struct{})}
	var sink pipeline.Sink = trackCounter{d.Sink, c.maxTrack}
	if clips != nil {
		sink = clipSink{sink, clips}
	}
	g.pipe = pipeline.New(po, d.Finder, d.Namer, sink, c.log)
	go func() {
		defer close(g.done)
		g.err = g.pipe.Run(ctx, g.feed)
	}()
	c.mu.Lock()
	c.pipe = g.pipe
	c.mu.Unlock()
	return g, nil
}

// wait sleeps d or until ctx ends, and reports whether the time passed.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *camera) run(ctx context.Context) {
	d := c.b.d
	defer close(c.done)
	defer func() {
		c.mu.Lock()
		c.setState(Stopped)
		c.src = nil
		c.mu.Unlock()
	}()

	// The sound is heard whether or not there is a picture, so it starts first
	// and is closed last.
	if d.Listen != nil && c.cfg.Listens() {
		if ear := d.Listen(ctx, c.cfg, c.scrub); ear != nil {
			c.mu.Lock()
			c.ear = ear
			c.mu.Unlock()
			defer ear.Close()
		}
	}

	var large Large
	if d.OpenLarge != nil && c.cfg.LargeURL != "" {
		c.log.Debug("the large stream is being started")
		l, err := d.OpenLarge(ctx, c.cfg)
		if err != nil {
			c.log.Warn("the large stream could not be started; pictures come from the small one", "detail", c.scrub(err.Error()))
		} else if l != nil {
			large = l
			c.mu.Lock()
			c.large = l
			c.mu.Unlock()
			defer large.Close()
		}
	}

	// Deferred here, so it runs after the pipeline has closed its last visits
	// and before the large stream's files are removed.
	var clips Clips
	if large != nil && d.Clips != nil {
		if clips = d.Clips(c.cfg, large); clips != nil {
			defer clips.Close()
		}
	}

	var g *generation
	defer func() {
		if g != nil {
			g.end()
		}
	}()
	backoff := d.BackoffMin
	for ctx.Err() == nil {
		// Rebuild the pipeline when its finder failed, or when the picture has
		// been gone so long that its open visits ought to be closed.
		if g != nil {
			select {
			case <-g.done:
				g.end()
				g = nil
			default:
				c.mu.Lock()
				gone := g.saw && (g.lost || d.Now().Sub(c.lastFrame) >= d.RebuildAfter)
				c.mu.Unlock()
				if gone {
					c.log.Info("the picture has been gone a while; the pipeline is built again once the camera is back")
					g.end()
					g = nil
				}
			}
		}
		if g == nil {
			var err error
			if g, err = c.newGeneration(ctx, large, clips); err != nil {
				c.fail("the camera could not be set up", err)
				if !wait(ctx, backoff) {
					return
				}
				backoff = min(backoff*2, d.BackoffMax)
				continue
			}
		}

		c.mu.Lock()
		c.setState(Starting)
		c.mu.Unlock()
		c.log.Debug("the camera is being opened")
		src, err := d.Open(ctx, c.cfg)
		var flowed time.Duration
		switch {
		case ctx.Err() != nil:
			if src != nil {
				src.Close()
			}
			return
		case err != nil:
			c.fail(classOf(err, "the camera could not be opened"), err)
		default:
			var why string
			flowed, why, err = c.feed(ctx, g, src)
			if ctx.Err() != nil {
				return
			}
			c.fail(classOf(err, why), err)
		}
		if flowed >= d.HealthyAfter {
			backoff = d.BackoffMin
		}
		if !wait(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, d.BackoffMax)
	}
}

// feed passes one open camera's frames on to the pipeline until the camera
// stops, the pipeline ends or the camera is stopped. It returns how long
// pictures flowed, a few words for why it ended and the error it ended with.
func (c *camera) feed(ctx context.Context, g *generation, src Frames) (flowed time.Duration, why string, err error) {
	d := c.b.d
	c.mu.Lock()
	c.src = src
	c.mu.Unlock()
	defer func() {
		s := src.Stats()
		src.Close()
		c.mu.Lock()
		c.oldDropped += s.Dropped
		c.oldRestarts += s.Restarts
		c.src = nil
		c.mu.Unlock()
	}()

	var first time.Time
	// A live source reconnects by itself and keeps its channel open, so silence
	// is timed here: soon it is said to have no picture, and after RebuildAfter
	// it is closed, which lets the pipeline be ended and its visits closed.
	stale := time.NewTimer(d.StaleAfter)
	defer stale.Stop()
	gone := time.NewTimer(d.RebuildAfter)
	defer gone.Stop()
	frames := src.Frames()
	for {
		select {
		case <-ctx.Done():
			return flowed, "the camera was stopped", nil
		case <-g.done:
			if g.err != nil {
				return flowed, "the bird finder failed", g.err
			}
			return flowed, "the bird finder stopped", nil
		case <-stale.C:
			c.mu.Lock()
			c.setState(NoPicture)
			c.mu.Unlock()
		case <-gone.C:
			g.lost = true
			return flowed, "the camera stopped sending pictures", nil
		case f, ok := <-frames:
			if !ok {
				err := src.Err()
				if !first.IsZero() {
					flowed = d.Now().Sub(first)
				}
				return flowed, "the camera stopped sending pictures", err
			}
			now := d.Now()
			if first.IsZero() {
				first = now
			}
			flowed = now.Sub(first)
			c.mu.Lock()
			c.lastFrame = now
			c.setState(Watching)
			c.mu.Unlock()
			g.saw = true
			c.still.offer(f, now) // before the pipeline has it: its buffers are used again
			select {
			case g.feed <- f:
			case <-g.done:
				f.Release()
			case <-ctx.Done():
				f.Release()
			}
			// Timed from here, so a slow pipeline is not taken for a silent camera.
			stale.Reset(d.StaleAfter)
			gone.Reset(d.RebuildAfter)
		}
	}
}
