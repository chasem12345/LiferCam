// Package listen listens to the cameras while the live program runs.
//
// Each camera has an Ear. The live program's ears take the sound from the
// ffmpeg that watches the pictures (shared.go); an ear can also run an ffmpeg
// of its own that reads only the sound. All ears hand their sound
// to one worker, which holds the one sound model and scores the windows of
// every camera in turn (internal/sound has the rules). The runs of windows that
// finish are handed to Save.
//
// Listening must never hold up the picture side: reading, scoring and saving
// are in goroutines of their own, no lock is held while a window is scored, and
// a camera has only a few seconds of sound waiting. When the box cannot keep
// up, the oldest of it is dropped, the run it was part of is ended, and the
// drop is counted.
package listen

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/sound"
)

// Model is the loaded sound model: what sound.Model is.
type Model interface {
	sound.Scorer
	Close()
}

// Camera is what an Ear needs to know of a camera, or of a microphone.
type Camera struct {
	Name, URL, Transport string
	// Mic says this is a microphone of its own, for the words used about it.
	Mic bool
	// Shared, when set, is where the watcher's ffmpeg puts the camera's sound:
	// the ear listens there and opens no connection of its own (shared.go).
	Shared *Shared
}

// The states of an ear, as Health says them.
const (
	Listening    = "listening"
	NoSound      = "no sound"
	NotListening = "not listening"
)

// The reasons an ear is not listening.
const (
	WhyOff     = "listening is switched off in Settings"
	WhyMissing = "the sound files are not in the models folder"
	WhyBroken  = "the sound files could not be loaded"
	WhyNoSound = "this camera sends no sound"
	WhyWaiting = "waiting for the camera's sound"
	WhyStopped = "the camera's sound stopped; trying again"
)

// Health is how listening to one camera is going. It holds no address.
type Health struct {
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	// Windows is how many windows of sound were scored, and Dropped how many
	// were thrown away because the box was behind.
	Windows int64 `json:"windows"`
	Dropped int64 `json:"dropped"`
	// WindowMS is the mean time one window took, in milliseconds.
	WindowMS float64 `json:"windowMs"`
}

// Status is how listening as a whole is going.
type Status struct {
	On      bool `json:"on"`
	Missing bool `json:"missing"` // the model files are not there
	Broken  bool `json:"broken"`  // they are there and would not load
	Loaded  bool `json:"loaded"`  // the model is in memory
	// LeftOut counts the times a species was heard in a window and dropped
	// because it is never recorded here, or is rare here this month and was
	// not heard clearly enough.
	LeftOut int64 `json:"leftOut"`
	// Fetch says how fetching the missing files is going, "" when it is not
	// (the live program fills it in).
	Fetch string `json:"fetch,omitempty"`
	// Model is the soundModel word of the model in use, and Window how long
	// its windows are.
	Model  string        `json:"model"`
	Window time.Duration `json:"-"`
}

// Spec is one sound model the hub can listen with.
type Spec struct {
	// Name is the soundModel setting's word for it.
	Name string
	// Dir holds its files, and Files names them; nil means Perch's.
	Dir   string
	Files []string
	// Shape is how it wants sound cut; the zero Shape means Perch's.
	Shape sound.Shape
	// Load loads it from Dir. Required.
	Load func(dir string) (Model, error)
}

func (s Spec) filled() Spec {
	if s.Files == nil {
		s.Files = []string{sound.BackboneFile, sound.HeadFile, sound.LabelFile}
	}
	if s.Shape == (sound.Shape{}) {
		s.Shape = sound.PerchShape
	}
	return s
}

// Options are what New needs. Zero times mean the defaults.
type Options struct {
	// Dir holds the sound model's files.
	Dir string
	// Load loads the model from Dir. Required.
	Load func(dir string) (Model, error)
	// Name, Files and Shape describe that model as a Spec does; left out, it
	// is Perch. SetModel changes all of it.
	Name  string
	Files []string
	Shape sound.Shape
	// Unlikely, when set, says which species must be heard twice before they
	// count here and now (sound.OneOff). Their runs are saved as held until
	// then.
	Unlikely func(id string) bool
	// Open opens a camera's sound. FFmpeg is used when nil.
	Open func(ctx context.Context, cam Camera) (Stream, error)
	// FFmpeg is the program to run ("ffmpeg").
	FFmpeg string
	// Allow, when set, says whether a species can be heard here at all.
	Allow func(id string) bool
	// FloorFor, when set, is how sure the model must be of one species here
	// and now, where that is more than the usual floor (sound.RareFloor).
	FloorFor func(id string) float64
	// Save keeps the runs a camera has finished.
	Save func(camera string, runs []sound.Run) error
	// Keep, when set, is given the sound of each saved run (32 kHz mono), on a
	// goroutine of its own (clips.go).
	Keep func(ctx context.Context, camera string, run sound.Run, pcm []int16) error
	// On says whether to listen; SetOn changes it.
	On  bool
	Log *slog.Logger

	// BackoffMin and BackoffMax bound the wait before a camera's sound is
	// opened again (5 s and 60 s).
	BackoffMin, BackoffMax time.Duration
	// NoSoundWait is how long a camera that sends no sound is left alone
	// (30 min). A change of its settings makes a new ear, which asks at once.
	NoSoundWait time.Duration
	// GapAfter is a pause in the sound that no run may span (4 s), and Stall
	// one after which ffmpeg is started again (20 s).
	GapAfter, Stall time.Duration
	// Recheck is how often missing model files are looked for again (30 s),
	// Reload how long after a failed load the next is tried (10 min), and Idle
	// how long the model stays in memory with no camera (30 s).
	Recheck, Reload, Idle time.Duration
	// Linger is how long a stream opened for the page stays after its last
	// listener left (3 s), and ViewGrace how long an ear is waited for before
	// one is opened (5 s).
	Linger, ViewGrace time.Duration
	// Waiting is how many windows of one camera may wait for the worker (4, of
	// Perch's length: a model with a shorter step may have as many more as fit
	// in the same time).
	Waiting int
}

// item is one thing for the worker to do for an ear.
type item struct {
	samples []float32 // one hop of new sound, nil for none
	at      time.Time // when the last of samples was read
	gap     bool      // the sound before this has ended: close its runs first
	end     int64     // the ear's count of samples after these
	bye     chan struct{}
}

type counters struct {
	windows, dropped int64
	took             time.Duration
}

// Hub holds the ears, the one model and the one worker that scores.
type Hub struct {
	o    Options
	wake chan struct{}
	stop chan struct{}
	done chan struct{} // closed when the worker has ended
	once sync.Once

	mu      sync.Mutex
	on      bool
	closed  bool
	broken  bool
	retryAt time.Time
	loaded  bool
	leftOut int64
	ears    []*Ear
	next    int // whose turn it is
	count   map[string]*counters
	shared  map[string]*Shared
	changed chan struct{} // closed and replaced when on or broken changes

	spec Spec         // the model in use; under mu
	gen  int          // goes up when spec changes; under mu
	hop  atomic.Int64 // spec.Shape.Hop, for the readers

	model    Model                    // the worker's alone
	modelGen int                      // the worker's alone: the gen model is of
	oneOff   map[string]*sound.OneOff // the worker's alone, by camera

	keep chan kept     // nil when no sound is kept
	kept chan struct{} // closed when what was queued has been written

	// The sources' filters and newest runs, under mu.
	filters map[string]config.SoundFilter
	recent  map[string][]sound.Run

	// The page's listeners (watch.go). tapMu may be held while mu is taken,
	// never the other way round.
	tapMu        sync.Mutex
	taps         map[string]*tap
	viewersEnded bool
	feeders      sync.WaitGroup
}

// New makes a Hub and starts its worker. It loads nothing until there is sound
// to score.
func New(o Options) *Hub {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.BackoffMin, 5*time.Second)
	def(&o.BackoffMax, max(time.Minute, o.BackoffMin))
	def(&o.NoSoundWait, 30*time.Minute)
	def(&o.GapAfter, 4*time.Second)
	def(&o.Stall, 20*time.Second)
	def(&o.Recheck, 30*time.Second)
	def(&o.Reload, 10*time.Minute)
	def(&o.Idle, 30*time.Second)
	def(&o.Linger, 3*time.Second)
	def(&o.ViewGrace, 5*time.Second)
	if o.Waiting <= 0 {
		o.Waiting = 4
	}
	if o.Open == nil {
		o.Open = ffmpegOpener(o.FFmpeg)
	}
	h := &Hub{o: o, on: o.On, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		count: map[string]*counters{}, shared: map[string]*Shared{}, changed: make(chan struct{}),
		taps: map[string]*tap{}, recent: map[string][]sound.Run{},
		spec: Spec{Name: o.Name, Dir: o.Dir, Files: o.Files, Shape: o.Shape, Load: o.Load}.filled(), oneOff: map[string]*sound.OneOff{}}
	h.hop.Store(int64(h.spec.Shape.Hop))
	if o.Keep != nil {
		h.keep, h.kept = make(chan kept, keepQueue), make(chan struct{})
		go h.keeper()
	}
	go h.work()
	return h
}

// SetOn switches listening on or off. Off ends every ear's ffmpeg, keeps what
// was heard up to then and unloads the model; it does not wait for that.
func (h *Hub) SetOn(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on == on {
		return
	}
	h.on = on
	// Switching it again is also how a failed load is tried again at once.
	h.broken, h.retryAt = false, time.Time{}
	h.signal()
}

// SetModel changes the model listened with. The runs open on the old one are
// ended and saved, and the new one is loaded when there is next a window to
// score. A spec with the name in use changes nothing.
func (h *Hub) SetModel(s Spec) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.Name == h.spec.Name {
		return
	}
	h.spec = s.filled()
	h.gen++
	h.hop.Store(int64(h.spec.Shape.Hop))
	h.broken, h.retryAt = false, time.Time{}
	clear(h.count) // the old model's times say nothing of the new one's
	h.signal()
}

func (h *Hub) current() (Spec, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.spec, h.gen
}

// signal tells the ears and the worker that something changed. The caller
// holds mu.
func (h *Hub) signal() {
	close(h.changed)
	h.changed = make(chan struct{})
	h.poke()
}

func (h *Hub) poke() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// missing says whether a model file is not there.
func (h *Hub) missing() bool {
	spec, _ := h.current()
	for _, f := range spec.Files {
		if st, err := os.Stat(filepath.Join(spec.Dir, f)); err != nil || st.Mode()&fs.ModeType != 0 {
			return true
		}
	}
	return false
}

// blocked says why no camera can be listened to now, "" when nothing stands in
// the way, and returns the channel that closes when that may have changed.
func (h *Hub) blocked() (why string, changed <-chan struct{}) {
	missing := h.missing()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.broken && !time.Now().Before(h.retryAt) {
		h.broken = false
	}
	switch {
	case !h.on:
		why = WhyOff
	case missing:
		why = WhyMissing
	case h.broken:
		why = WhyBroken
	}
	return why, h.changed
}

// Status says how listening is going.
func (h *Hub) Status() Status {
	missing := h.missing()
	h.mu.Lock()
	defer h.mu.Unlock()
	return Status{On: h.on, Missing: missing, Broken: h.broken, Loaded: h.loaded, LeftOut: h.leftOut,
		Model: h.spec.Name, Window: sound.Duration(h.spec.Shape.Window)}
}

// Close keeps what was heard, ends every ear and unloads the model. It is safe
// to call more than once.
func (h *Hub) Close() {
	h.once.Do(func() {
		h.EndViewers()
		h.mu.Lock()
		h.closed = true
		ears := slices.Clone(h.ears)
		h.mu.Unlock()
		for _, e := range ears {
			e.Close()
		}
		close(h.stop)
	})
	<-h.done
	if h.kept != nil {
		<-h.kept // what was queued is written before the store closes
	}
}

// push queues sound, or the end of it, for the worker. It never waits.
func (h *Hub) push(e *Ear, it item) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if it.samples != nil {
		waiting := 0
		for _, q := range e.queue {
			if q.samples != nil {
				waiting++
			}
		}
		if waiting >= max(h.o.Waiting, h.o.Waiting*sound.Hop/h.spec.Shape.Hop) {
			// The oldest window goes. What follows it no longer joins up with
			// what came before.
			i := slices.IndexFunc(e.queue, func(q item) bool { return q.samples != nil })
			e.queue = slices.Delete(e.queue, i, i+1)
			if i < len(e.queue) {
				e.queue[i].gap = true
			} else {
				it.gap = true
			}
			c := h.counters(e.cam.Name)
			if c.dropped == 0 {
				h.o.Log.Warn("the box cannot keep up with the sound; some of it is not listened to", "camera", e.cam.Name)
			}
			c.dropped++
		}
	} else if it.bye == nil && len(e.queue) > 0 {
		if last := e.queue[len(e.queue)-1]; last.samples == nil && last.bye == nil {
			return // the end is queued already
		}
	}
	e.queue = append(e.queue, it)
	h.poke()
}

// counters are a camera's figures, kept by name so that they carry on when the
// camera is started again. The caller holds mu.
func (h *Hub) counters(name string) *counters {
	c := h.count[name]
	if c == nil {
		c = &counters{}
		h.count[name] = c
	}
	return c
}

// take is the next thing to do, one camera after another.
func (h *Hub) take() (*Ear, item, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.ears {
		e := h.ears[(h.next+i)%len(h.ears)]
		if len(e.queue) > 0 {
			it := e.queue[0]
			e.queue = e.queue[1:]
			h.next = (h.next + i + 1) % len(h.ears)
			return e, it, true
		}
	}
	return nil, item{}, false
}

func (h *Hub) work() {
	defer close(h.done)
	defer h.unload()
	if h.keep != nil {
		defer close(h.keep) // only the worker queues
	}
	tick := time.NewTicker(min(time.Second, h.o.Idle))
	defer tick.Stop()
	var empty time.Time // since when there has been no ear
	for {
		h.mu.Lock()
		on, ears, gen := h.on, len(h.ears), h.gen
		h.mu.Unlock()
		switch {
		case ears > 0:
			empty = time.Time{}
		case empty.IsZero():
			empty = time.Now()
		}
		if !on || gen != h.modelGen || (ears == 0 && time.Since(empty) >= h.o.Idle) {
			h.unload()
		}
		if e, it, ok := h.take(); ok {
			h.handle(e, it)
			continue
		}
		select {
		case <-h.wake:
		case <-tick.C:
		case <-h.stop:
			return
		}
	}
}

// handle does one item. Only the worker calls it, so it alone uses an ear's
// Listener.
func (h *Hub) handle(e *Ear, it item) {
	spec, gen := h.current()
	if e.gen != gen {
		// Another model: what the old one heard ends here.
		h.save(e, e.listener.Break())
		e.sounds.restart()
		e.listen(spec, gen)
		e.lost = false
	}
	if it.bye != nil {
		h.save(e, e.listener.Break())
		e.sounds.restart()
		h.mu.Lock()
		h.ears = slices.DeleteFunc(h.ears, func(x *Ear) bool { return x == e })
		h.next = 0
		h.mu.Unlock()
		close(it.bye)
		return
	}
	if it.gap || e.lost {
		h.save(e, e.listener.Break())
		e.sounds.restart()
		e.lost = false
	}
	if it.samples == nil {
		return
	}
	h.mu.Lock()
	skip := !h.on || e.closing
	h.mu.Unlock()
	if skip || !h.load(spec, gen) {
		e.lost = true // what was not scored is a gap
		return
	}
	e.sounds.feed(len(it.samples), it.end)
	runs, err := e.listener.Feed(context.Background(), it.samples, it.at)
	h.save(e, runs)
	if err != nil {
		h.o.Log.Warn("a window of sound could not be scored", "camera", e.cam.Name, "error", err)
		e.lost = true
	}
}

func (h *Hub) save(e *Ear, runs []sound.Run) {
	if len(runs) == 0 || h.o.Save == nil {
		return
	}
	o := h.oneOff[e.cam.Name]
	if o == nil {
		o = &sound.OneOff{Unlikely: h.o.Unlikely}
		h.oneOff[e.cam.Name] = o
	}
	// The runs are of the ear's model, also when it is about to be changed.
	o.Window = sound.Duration(e.sounds.length)
	released := o.Judge(runs)
	for _, r := range runs {
		if r.Held {
			h.o.Log.Info("heard once, and unlikely here: held until heard again", "camera", e.cam.Name, "species", r.ID, "p", r.P)
		}
	}
	for _, r := range released {
		h.o.Log.Info("heard again: a held sound counts now", "camera", e.cam.Name, "species", r.ID, "heard", r.Start)
	}
	// Those released are saved again, ahead of what released them; their sound
	// was kept when they were first saved.
	h.remember(e.cam.Name, append(slices.Clone(released), runs...))
	err := h.o.Save(e.cam.Name, append(released, runs...))
	if err != nil {
		h.o.Log.Error("what was heard could not be saved", "camera", e.cam.Name, "error", err)
	}
	h.keepRuns(e, runs, err == nil)
}

// load brings the model into memory when it is not there.
func (h *Hub) load(spec Spec, gen int) bool {
	if h.model != nil && h.modelGen == gen {
		return true
	}
	h.unload()
	h.mu.Lock()
	wait := h.broken && time.Now().Before(h.retryAt)
	h.mu.Unlock()
	if wait || h.missing() {
		return false
	}
	start := time.Now()
	m, err := spec.Load(spec.Dir)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		h.o.Log.Error("the sound model could not be loaded; not listening", "error", err)
		h.broken, h.retryAt = true, time.Now().Add(h.o.Reload)
		h.signal()
		return false
	}
	h.model, h.modelGen, h.loaded, h.broken = m, gen, true, false
	h.o.Log.Info("the sound model is loaded", "model", spec.Name, "took", time.Since(start).Round(time.Millisecond))
	return true
}

func (h *Hub) unload() {
	if h.model == nil {
		return
	}
	h.model.Close()
	h.model = nil
	h.mu.Lock()
	h.loaded = false
	h.mu.Unlock()
	h.o.Log.Info("the sound model is unloaded")
}

// scorer is an ear's way to the shared model. It runs on the worker.
type scorer struct {
	h     *Hub
	shape sound.Shape
}

// Shape is the model's, so that the Listener cuts the sound as it wants it.
func (s scorer) Shape() sound.Shape { return s.shape }

func (s scorer) Window(ctx context.Context, samples []float32) ([]sound.Score, error) {
	scores, err := s.h.model.Window(ctx, samples)
	allow, floorFor := s.h.o.Allow, s.h.o.FloorFor
	if err != nil || (allow == nil && floorFor == nil) {
		return scores, err
	}
	// The Listener does the dropping; this only counts what it will drop.
	var out int64
	for _, sc := range scores {
		if sc.P < sound.DefaultFloor {
			continue
		}
		if (allow != nil && !allow(sc.ID)) || (floorFor != nil && sc.P < floorFor(sc.ID)) {
			out++
		}
	}
	if out > 0 {
		s.h.mu.Lock()
		s.h.leftOut += out
		s.h.mu.Unlock()
	}
	return scores, nil
}
