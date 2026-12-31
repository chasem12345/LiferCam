// Package pipeline is what happens to one camera's frames: notice motion,
// find the birds, follow each one, keep its best pictures, name it when it
// leaves, and group the named birds into visits.
//
// The frame loop never waits for the namer. Naming one bird takes far longer
// than the gap between two frames, so finished birds go to a second goroutine
// that names them, saves them and builds the visits, in the order they
// finished.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/motion"
	"lifercam/internal/pick"
	"lifercam/internal/track"
	"lifercam/internal/visit"
)

// Finder finds the birds in a frame's finder picture (core.Frame.Det) and
// returns their boxes divided by scale: full-frame pixels, counted from the top
// left of what the finder picture holds (core.Frame.InFrame places them).
type Finder interface {
	Find(ctx context.Context, det []byte, scale float64) ([]core.Detection, error)
}

// Namer names the one bird shown in the crops: the likeliest species first.
type Namer interface {
	Name(ctx context.Context, crops []*image.RGBA) ([]core.Candidate, error)
}

// Better takes a finished bird's pictures from a better copy of the same
// moments (the camera's large stream, kept on disk undecoded) when the frames
// being watched are the small stream.
type Better interface {
	// Watch is given every frame, before it is released.
	Watch(f *core.Frame)
	// Improve swaps the pictures it can and returns how many it swapped.
	Improve(ctx context.Context, tr *core.Track) int
}

// Sink is where finished tracks and visits go (the store).
type Sink interface {
	// Track saves a finished bird. note says why it is in no visit ("" when
	// it may be in one).
	Track(tr core.Track, note string) error
	// Visit saves a visit as it stands; closed says it will not change again.
	Visit(v core.Visit, closed bool) error
}

// Options are one camera's settings. Zero values mean the defaults.
type Options struct {
	Camera string

	// Hold keeps the finder running this long after the last motion (3 s).
	Hold time.Duration
	// IdleEvery runs the finder at least this often when nothing moves, so a
	// bird that arrived unnoticed is still found (5 s). Negative turns it off.
	IdleEvery time.Duration
	// AlwaysFind runs the finder on every frame, whatever the motion check
	// says. For comparing against the gated run.
	AlwaysFind bool
	// QuietAfter and QuietEvery: some pictures never stop moving (lights
	// flickering through leaves at night, a windy day), so the motion check
	// alone would have the finder look at every frame of an empty feeder; on
	// the feeder camera at night that was 99% of frames. When the finder has
	// found nothing at all for QuietAfter (20 s) it looks only every QuietEvery
	// (1 s) for as long as that lasts, and goes back to every frame the moment
	// it finds something. A bird that lands in such a spell is found up to
	// QuietEvery later. A negative QuietAfter turns this off.
	QuietAfter, QuietEvery time.Duration

	// MinSide drops boxes whose longer side is under this many full-frame
	// pixels: too small to name (24).
	MinSide float64
	// MaxShotSide is the largest side of a kept picture in pixels (768).
	MaxShotSide int

	// NameMin is the probability from which a bird is named (0.50).
	NameMin float64
	// FirstMin and FirstFor are the stricter bar a species must clear once
	// before it is named at this camera at all: one sighting that lasted
	// FirstFor or longer with a probability of FirstMin or more (0.70, 2 s).
	// Until then its sightings stay unnamed, the guess kept among their
	// candidates. Brief, blurred birds get wrong names one at a time; the birds
	// that really come here are soon seen clearly. A negative FirstMin turns
	// the rule off.
	FirstMin float64
	FirstFor time.Duration
	// Regulars are species that cleared that bar at this camera before this
	// run.
	Regulars []string
	// Confirmed says whether the owner has said yes to a species on Check.
	// When it is set, a species without that yes is named only from
	// UnconfirmedMin (0.90), on every sighting, not only the first: one lucky
	// clear sighting must not open the way for a run of weak guesses. The
	// owner's corrections on 29 Dec 2026 were such guesses (median p 0.65).
	// A sighting under the bar stays unnamed and shows as "could be". A
	// negative UnconfirmedMin turns the rule off; without Confirmed (a replay)
	// it does not apply.
	Confirmed      func(id string) bool
	UnconfirmedMin float64
	// Outside, when set, reports that a species has never been recorded where
	// the camera is (its state). A bird whose first guess is such a species is
	// not named by the box, however sure the namer is and whatever was named
	// here before: it keeps its guesses and waits for a person's yes.
	// OutsideNote is the note such a sighting is saved with ("never recorded
	// here" when empty).
	Outside     func(id string) bool
	OutsideNote string
	// TopN is how many candidates are kept with each bird (5).
	TopN int
	// StillIgnoreAfter: something that never moved for this long is not a
	// visitor (a decoy, a feeder part) and is kept out of the visits (10 min).
	StillIgnoreAfter time.Duration
	// Queue is how many finished birds may wait for the namer (64). When it is
	// full the frame loop waits.
	Queue int

	// AfterTrackID is the highest track number this camera has already used in
	// this run: the first new track is the next number. 0 (the default) starts at
	// 1. A camera started again within a run sets it so no saved sighting is
	// overwritten (tracks are filed under run, camera and number).
	AfterTrackID int64

	// Better, when set, is asked to swap each finished bird's pictures for
	// better ones before the bird is named.
	Better Better

	// Areas, when set, gives the camera's named areas of the picture. It is asked
	// as each bird is named, so areas changed meanwhile apply at once.
	Areas func() []core.Area

	Motion motion.Options
	Track  track.Options
	Pick   pick.Options
	Visit  visit.Options
}

func (o Options) fixed() Options {
	if o.Hold <= 0 {
		o.Hold = 3 * time.Second
	}
	if o.IdleEvery == 0 {
		o.IdleEvery = 5 * time.Second
	}
	if o.QuietAfter == 0 {
		o.QuietAfter = 20 * time.Second
	}
	if o.QuietEvery <= 0 {
		o.QuietEvery = time.Second
	}
	if o.MinSide <= 0 {
		o.MinSide = 24
	}
	if o.MaxShotSide <= 0 {
		o.MaxShotSide = 768
	}
	if o.NameMin <= 0 {
		o.NameMin = 0.50
	}
	if o.FirstMin == 0 {
		o.FirstMin = 0.70
	}
	if o.FirstFor <= 0 {
		o.FirstFor = 2 * time.Second
	}
	if o.UnconfirmedMin == 0 {
		o.UnconfirmedMin = 0.90
	}
	if o.OutsideNote == "" {
		o.OutsideNote = "never recorded here"
	}
	if o.TopN <= 0 {
		o.TopN = 5
	}
	if o.StillIgnoreAfter <= 0 {
		o.StillIgnoreAfter = 10 * time.Minute
	}
	if o.Queue <= 0 {
		o.Queue = 64
	}
	// A settings group left wholly empty means "the defaults". (Some of the
	// defaults are true or non-zero, so an empty group is not the same thing.)
	if o.Track == (track.Options{}) {
		o.Track = track.DefaultOptions()
	}
	if o.Pick == (pick.Options{}) {
		o.Pick = pick.DefaultOptions()
	}
	if o.Visit == (visit.Options{}) {
		o.Visit = visit.DefaultOptions()
	}
	return o
}

// Status is a camera's running figures.
type Status struct {
	Camera string `json:"camera"`
	// Line is the figures in one sentence, for the page.
	Line string `json:"line"`

	Frames     int64 `json:"frames"`
	FinderRuns int64 `json:"finderRuns"`
	Boxes      int64 `json:"boxes"`
	InView     int   `json:"inView"`
	Sightings  int64 `json:"sightings"` // finished tracks
	Named      int64 `json:"named"`
	// Held is sightings left unnamed only because their species has not had
	// its first clear sighting at this camera yet.
	Held int64 `json:"held"`
	// Outside is sightings left unnamed because their first guess is a species
	// never recorded where the camera is.
	Outside int64 `json:"outside"`
	// Joined is boxes left out because another of the camera's windows had
	// found the same bird.
	Joined int64 `json:"joined,omitempty"`
	// NoBird is sightings dropped because every picture of them was looked at
	// again in the large stream and none showed a bird.
	NoBird int64 `json:"noBird"`
	// BetterShots is pictures swapped for ones from the better stream, and
	// PlainShots pictures that could not be (both 0 with no better stream).
	BetterShots int64 `json:"betterShots"`
	PlainShots  int64 `json:"plainShots"`
	Visits      int64 `json:"visits"`  // closed visits
	Waiting     int   `json:"waiting"` // finished birds waiting for the namer
	Errors      int64 `json:"errors"`

	// Milliseconds, averaged over recent runs.
	MotionMS float64 `json:"motionMs"`
	FinderMS float64 `json:"finderMs"`
	CutMS    float64 `json:"cutMs"`
	NamerMS  float64 `json:"namerMs"`  // per bird (all its pictures)
	BetterMS float64 `json:"betterMs"` // per bird, fetching its better pictures
	// FramesPerSecond is how fast frames are being worked through, by the
	// wall clock (above the camera's rate in a replay).
	FramesPerSecond float64   `json:"framesPerSecond"`
	LastFrame       time.Time `json:"lastFrame"`
}

// Camera runs the pipeline for one camera.
type Camera struct {
	o      Options
	finder Finder
	namer  Namer
	sink   Sink
	log    *slog.Logger

	mu sync.Mutex
	st Status
	// finderFrames is frames the finder ran on, and views how many windows
	// each frame has. With several windows FinderRuns counts each window's run,
	// so it can be more than the frames.
	finderFrames int64
	views        int

	waiting atomic.Int64

	// regulars is the species that may be named here. Only the naming
	// goroutine touches it once Run has started.
	regulars map[string]bool
}

// New makes a camera pipeline. log may be nil.
func New(o Options, finder Finder, namer Namer, sink Sink, log *slog.Logger) *Camera {
	if log == nil {
		log = slog.Default()
	}
	o = o.fixed()
	regulars := make(map[string]bool, len(o.Regulars))
	for _, id := range o.Regulars {
		regulars[id] = true
	}
	return &Camera{o: o, finder: finder, namer: namer, sink: sink, log: log.With("camera", o.Camera), st: Status{Camera: o.Camera}, regulars: regulars}
}

// ema folds a new sample into a running average.
func ema(avg *float64, sample float64) {
	if *avg == 0 {
		*avg = sample
		return
	}
	*avg += (sample - *avg) * 0.1
}

func msSince(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

// Status returns the running figures.
func (c *Camera) Status() Status {
	c.mu.Lock()
	s := c.st
	frames, views := c.finderFrames, c.views
	c.mu.Unlock()
	s.Waiting = int(c.waiting.Load())
	share := 0.0
	if s.Frames > 0 {
		share = 100 * float64(frames) / float64(s.Frames)
	}
	s.Line = fmt.Sprintf("%.1f frames a second · finder %.0f ms on %.0f%% of frames · namer %.0f ms a bird · %d in view · %d sightings, %d named, %d held back, %d visits closed · %d waiting",
		s.FramesPerSecond, s.FinderMS, share, s.NamerMS, s.InView, s.Sightings, s.Named, s.Held, s.Visits, s.Waiting)
	if views > 1 {
		s.Line += fmt.Sprintf(" · %d finder runs in %d windows, %d boxes joined", s.FinderRuns, views, s.Joined)
	}
	if s.Outside > 0 {
		s.Line += fmt.Sprintf(" · %d waiting for a yes (%s)", s.Outside, c.o.OutsideNote)
	}
	if c.o.Better != nil {
		s.Line += fmt.Sprintf(" · %d of %d pictures from the large stream, %.0f ms a bird · %d without a bird there", s.BetterShots, s.BetterShots+s.PlainShots, s.BetterMS, s.NoBird)
	}
	return s
}

// work is one job for the naming goroutine, in frame order.
type work struct {
	track *core.Track // a finished bird, or nil
	still bool        // it never moved
	// A tick: the newest frame's time and the start of the oldest bird still
	// being followed (zero when there is none), so visits can be closed.
	tick   time.Time
	oldest time.Time
}

// Run works through frames until the channel closes or ctx ends, then ends
// every bird still in view, closes every visit and returns. A frame is
// released as soon as it has been looked at.
func (c *Camera) Run(ctx context.Context, frames <-chan *core.Frame) error {
	o := c.o
	var views []viewState // one for each of the camera's windows
	trk := track.NewAfter(o.Camera, o.Track, o.AfterTrackID)
	keepers := map[int64]*pick.Keeper{}
	stillIDs := map[int64]bool{}

	jobs := make(chan work, o.Queue)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.namingLoop(ctx, jobs)
	}()
	send := func(w work) {
		if w.track != nil {
			c.waiting.Add(1)
		}
		jobs <- w
	}
	finish := func(tr core.Track) {
		if k := keepers[tr.ID]; k != nil {
			tr.Shots = k.Shots()
			delete(keepers, tr.ID)
		}
		still := stillIDs[tr.ID]
		delete(stillIDs, tr.ID)
		send(work{track: &tr, still: still})
	}

	var (
		lastTick, last time.Time
		runErr         error
		rateFrom       = time.Now()
		rateFrames     int64
	)
loop:
	for {
		var f *core.Frame
		var ok bool
		select {
		case <-ctx.Done():
			break loop
		case f, ok = <-frames:
			if !ok {
				break loop
			}
		}
		last = f.Time
		if o.Better != nil {
			o.Better.Watch(f)
		}

		for len(views) < f.Views() {
			views = append(views, viewState{mot: motion.New(o.Motion)})
		}
		// With several windows, a bird being followed keeps only the windows
		// near it at work.
		var live []core.Box
		if f.Views() > 1 {
			live = trk.Boxes()
		}

		// Which windows the finder must look at in this frame.
		var motionMS float64
		var wanted []int
		for i := 0; i < f.Views(); i++ {
			v, st := f.View(i), &views[i]
			t0 := time.Now()
			m := st.mot.UpdateView(v, f.W, f.H)
			motionMS += msSince(t0)
			if m.Moving {
				st.holdUntil = f.Time.Add(o.Hold)
			}
			following := trk.Live() > 0
			if f.Views() > 1 {
				following = nearAny(live, windowOf(v, f.W, f.H))
			}
			if st.lastFound.IsZero() || following {
				st.lastFound = f.Time
			}
			need := o.AlwaysFind || m.Warmup || following ||
				(o.IdleEvery > 0 && (st.lastFind.IsZero() || f.Time.Sub(st.lastFind) >= o.IdleEvery))
			if !need && (m.Moving || f.Time.Before(st.holdUntil)) {
				quiet := o.QuietAfter > 0 && f.Time.Sub(st.lastFound) >= o.QuietAfter
				need = !quiet || f.Time.Sub(st.lastFind) >= o.QuietEvery
			}
			if need {
				wanted = append(wanted, i)
			}
		}

		// The finder looks at them at the same moment when there are several, so
		// a camera with three boxes does not take three times as long a frame. How
		// many really run together is the model's own limit (MaxFinders).
		var found []seen
		finderMS := -1.0
		runs := len(wanted)
		if runs > 0 {
			t0 := time.Now()
			boxes := make([][]core.Detection, runs)
			errs := make([]error, runs)
			if runs == 1 {
				v := f.View(wanted[0])
				boxes[0], errs[0] = c.finder.Find(ctx, v.Det, v.Scale)
			} else {
				var wg sync.WaitGroup
				for k, i := range wanted {
					wg.Add(1)
					go func(k int, v core.View) {
						defer wg.Done()
						boxes[k], errs[k] = c.finder.Find(ctx, v.Det, v.Scale)
					}(k, f.View(i))
				}
				wg.Wait()
			}
			if err := errors.Join(errs...); err != nil {
				f.Release()
				if ctx.Err() == nil {
					runErr = fmt.Errorf("the bird finder failed on camera %s: %w", o.Camera, err)
				}
				break loop
			}
			finderMS = msSince(t0)
			for k, i := range wanted {
				v, st := f.View(i), &views[i]
				st.lastFind = f.Time
				for _, d := range boxes[k] {
					raw := v.InFrame(d.Box)
					b, inside := clip(raw, f.W, f.H)
					if !inside || max(b.W(), b.H()) < o.MinSide {
						continue
					}
					// Only a box that is kept counts as a bird found: a speck
					// the finder returns on every run at night must not stop
					// it resting.
					st.lastFound = f.Time
					found = append(found, seen{
						Detection: core.Detection{Box: b, Score: d.Score}, view: i,
						cut: f.Views() > 1 && cutByWindow(raw, windowOf(v, f.W, f.H), f.W, f.H, edgeSlack/v.Scale),
					})
				}
			}
		}
		dets, joined := join(found)

		up := trk.Update(f.Time, dets)
		cutMS := -1.0
		for _, a := range up.Active {
			if a.Still {
				stillIDs[a.ID] = true
			}
			if !a.Matched || a.DetIndex < 0 || a.DetIndex >= len(dets) {
				continue
			}
			k := keepers[a.ID]
			if k == nil {
				k = pick.NewKeeper(o.Pick)
				keepers[a.ID] = k
			}
			d := dets[a.DetIndex]
			if !k.Want(f.Time, d, f.W, f.H) {
				continue
			}
			t0 := time.Now()
			crop := pick.Cut(f, d.Box, o.MaxShotSide)
			k.Offer(core.Shot{Time: f.Time, Box: d.Box, FrameW: f.W, FrameH: f.H, Score: d.Score, Crop: crop})
			cutMS = max(cutMS, 0) + msSince(t0)
		}
		for _, tr := range up.Ended {
			finish(tr)
		}
		f.Release()

		if lastTick.IsZero() || last.Sub(lastTick) >= time.Second {
			lastTick = last
			send(work{tick: last, oldest: oldestMoving(trk, up, last)})
		}

		rateFrames++
		c.mu.Lock()
		c.st.Frames++
		c.st.LastFrame = last
		c.st.InView = len(up.Active)
		c.views = f.Views()
		c.st.Joined += int64(joined)
		ema(&c.st.MotionMS, motionMS)
		if finderMS >= 0 {
			c.st.FinderRuns += int64(runs)
			c.finderFrames++
			c.st.Boxes += int64(len(dets))
			ema(&c.st.FinderMS, finderMS)
		}
		if cutMS >= 0 {
			ema(&c.st.CutMS, cutMS)
		}
		if el := time.Since(rateFrom); el >= 2*time.Second {
			c.st.FramesPerSecond = float64(rateFrames) / el.Seconds()
			rateFrom, rateFrames = time.Now(), 0
		}
		c.mu.Unlock()
	}

	// The end: every bird still in view is finished, then every visit closed.
	if !last.IsZero() {
		for _, tr := range trk.Flush(last) {
			finish(tr)
		}
	}
	close(jobs)
	<-done
	c.mu.Lock()
	c.st.InView = 0
	c.mu.Unlock()
	return runErr
}

// oldestMoving is the start of the oldest bird still being followed, leaving
// out anything that never moves: a decoy is followed for hours, and counting
// it would keep every visit open for as long. Zero when there is none.
func oldestMoving(trk *track.Tracker, up track.Update, now time.Time) time.Time {
	var oldest time.Time
	for _, a := range up.Active {
		if a.Still {
			continue
		}
		if start := now.Add(-a.Age); oldest.IsZero() || start.Before(oldest) {
			oldest = start
		}
	}
	// Birds seen but not yet confirmed are not in Active; they are at most a
	// couple of seconds old.
	if trk.Live() > len(up.Active) {
		if start := now.Add(-2 * time.Second); oldest.IsZero() || start.Before(oldest) {
			oldest = start
		}
	}
	return oldest
}

// clip cuts a box to the frame and reports false when nothing is left.
func clip(b core.Box, w, h int) (core.Box, bool) {
	c := core.Box{max(b[0], 0), max(b[1], 0), min(b[2], float64(w)), min(b[3], float64(h))}
	return c, c.W() > 0 && c.H() > 0
}

// namingLoop names finished birds, saves them and builds the visits. It ends
// when jobs is closed, after closing every open visit.
//
// Naming goes on after ctx ends for the birds already waiting, with a fresh
// context: stopping the program must not lose the birds it had already seen.
func (c *Camera) namingLoop(ctx context.Context, jobs <-chan work) {
	asm := visit.New(c.o.Visit)
	emit := func(evs []visit.Event) {
		for _, ev := range evs {
			closed := ev.Kind == visit.Closed
			if err := c.sink.Visit(ev.Visit, closed); err != nil {
				c.fail("a visit could not be saved", err)
			}
			if closed {
				c.mu.Lock()
				c.st.Visits++
				c.mu.Unlock()
			}
		}
	}
	for w := range jobs {
		if w.track == nil {
			emit(asm.Tick(w.tick, w.oldest))
			continue
		}
		tr := *w.track
		nameCtx := ctx
		if ctx.Err() != nil {
			var cancel context.CancelFunc
			nameCtx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
		}
		note, waits := c.name(nameCtx, &tr)
		if note == "" && w.still && tr.End.Sub(tr.Start) >= c.o.StillIgnoreAfter {
			note = "never moved"
		}
		var evs []visit.Event
		if note == "" {
			before := asm.Stats().Ignored
			evs = asm.Add(tr)
			if asm.Stats().Ignored > before {
				note = "too brief"
			}
		}
		// A sighting that waits for a yes is in a visit like any other unnamed
		// one; its note only says why the box did not name it.
		if note == "" {
			note = waits
		}
		c.log.Debug("a sighting ended", "species", tr.Species, "p", fmt.Sprintf("%.2f", tr.P),
			"seconds", fmt.Sprintf("%.1f", tr.End.Sub(tr.Start).Seconds()), "pictures", len(tr.Shots), "note", note)
		// The track is saved before its visit, which refers to it.
		if err := c.sink.Track(tr, note); err != nil {
			c.fail("a sighting could not be saved", err)
		}
		emit(evs)
		c.waiting.Add(-1)
		c.mu.Lock()
		c.st.Sightings++
		if tr.Species != "" {
			c.st.Named++
		}
		c.mu.Unlock()
	}
	emit(asm.Flush())
}

// NoBirdNote is the note of a sighting that was dropped because the large
// stream showed no bird where the small one had found it.
const NoBirdNote = "no bird in the large picture"

// name fills in the track's species from its pictures. It returns a note when
// the bird could not even be tried (the sighting is then in no visit), and
// waits when the bird was tried but its name is left for a person to give.
func (c *Camera) name(ctx context.Context, tr *core.Track) (note, waits string) {
	// Asked first: the areas were drawn on the watched picture, and a better
	// picture's box is in the large stream's pixels, which may frame it
	// differently.
	if c.o.Areas != nil {
		tr.Area = core.AreaOf(c.o.Areas(), tr.Shots)
	}
	if c.o.Better != nil && len(tr.Shots) > 0 {
		t0 := time.Now()
		n := c.o.Better.Improve(ctx, tr)
		c.mu.Lock()
		c.st.BetterShots += int64(n)
		c.st.PlainShots += int64(len(tr.Shots) - n)
		ema(&c.st.BetterMS, msSince(t0))
		c.mu.Unlock()
		settle(tr.Shots)
	}
	var crops []*image.RGBA
	looked, birds := 0, 0
	for _, s := range tr.Shots {
		if s.Second != core.SecondNone {
			looked++
		}
		if s.Second == core.SecondBird {
			birds++
		}
	}
	if looked == len(tr.Shots) && looked > 0 && birds == 0 {
		// Every picture was looked at again in the large stream and none shows
		// a bird: a feeder or a shadow that the small picture took for one.
		c.mu.Lock()
		c.st.NoBird++
		c.mu.Unlock()
		return NoBirdNote, ""
	}
	for _, s := range tr.Shots {
		// With a picture that does show a bird, the ones that do not would
		// only water the answer down.
		if s.Crop != nil && !(birds > 0 && s.Second == core.SecondNoBird) {
			crops = append(crops, s.Crop)
		}
	}
	if len(crops) == 0 {
		return "no picture", ""
	}
	t0 := time.Now()
	cands, err := c.namer.Name(ctx, crops)
	if err != nil {
		if ctx.Err() != nil {
			// The program is stopping: not a fault, and not worth an error line.
			return "stopped before it was named", ""
		}
		c.fail("a bird could not be named", err)
		return "naming failed", ""
	}
	c.mu.Lock()
	ema(&c.st.NamerMS, msSince(t0))
	c.mu.Unlock()
	if len(cands) > c.o.TopN {
		cands = cands[:c.o.TopN]
	}
	tr.Candidates = cands
	if len(cands) > 0 && cands[0].P >= c.o.NameMin {
		switch {
		case c.o.Outside != nil && c.o.Outside(cands[0].ID):
			// Asked before mayName, so such a bird never becomes a regular.
			c.mu.Lock()
			c.st.Outside++
			c.mu.Unlock()
			c.log.Info("a sighting waits for a yes: its first guess was never recorded here", "species", cands[0].ID, "p", fmt.Sprintf("%.2f", cands[0].P))
			return "", c.o.OutsideNote
		case c.mayName(cands[0], tr.End.Sub(tr.Start)):
			tr.Species, tr.P = cands[0].ID, cands[0].P
		default:
			c.mu.Lock()
			c.st.Held++
			c.mu.Unlock()
		}
	}
	return "", ""
}

// ClearScore is the finder score from which the second look found the bird
// clearly (the same bar package hires uses to take a bird inside a box).
const ClearScore = 0.5

// settle re-marks a bird's pictures once the large stream has been looked at,
// and puts them best first again. The picker marked them on the small stream,
// where a bare feeder can look like a bird; the second look knows better. A
// picture in which it found no bird gets the mark 0, one in which it found the
// bird only weakly (under ClearScore) a tenth of its mark. The picker's marks
// lie well within a factor of ten of each other, so the picture shown for a
// sighting and for its visit is one with a clear bird whenever there is one.
// Pictures that were not looked at again keep their mark.
func settle(shots []core.Shot) {
	for i := range shots {
		switch s := &shots[i]; {
		case s.Second == core.SecondNoBird:
			s.Quality = 0
		case s.Second == core.SecondBird && s.Score < ClearScore:
			s.Quality *= 0.1
		}
	}
	sort.SliceStable(shots, func(a, b int) bool { return shots[a].Quality > shots[b].Quality })
}

// mayName says whether a sighting that reached NameMin gets its name: a
// species the owner has not said yes to must reach UnconfirmedMin; then its
// species is a regular here, or this sighting is clear enough to make it one.
func (c *Camera) mayName(best core.Candidate, seen time.Duration) bool {
	if c.o.Confirmed != nil && c.o.UnconfirmedMin > 0 && best.P < c.o.UnconfirmedMin && !c.o.Confirmed(best.ID) {
		return false
	}
	if c.o.FirstMin < 0 || c.regulars[best.ID] {
		return true
	}
	if best.P >= c.o.FirstMin && seen >= c.o.FirstFor {
		c.regulars[best.ID] = true
		c.log.Info("a species had its first clear sighting here", "species", best.ID, "p", fmt.Sprintf("%.2f", best.P), "seconds", fmt.Sprintf("%.1f", seen.Seconds()))
		return true
	}
	return false
}

func (c *Camera) fail(what string, err error) {
	c.log.Error(what, "error", err)
	c.mu.Lock()
	c.st.Errors++
	c.mu.Unlock()
}
