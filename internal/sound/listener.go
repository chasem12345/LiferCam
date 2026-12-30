package sound

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// MaxRuns is the most runs LiferList keeps for one recording (see Cap).
const MaxRuns = 60

// Scorer scores one window of sound. *Model is the real one. It must not keep
// samples, and the slice it returns becomes the caller's.
type Scorer interface {
	Window(ctx context.Context, samples []float32) ([]Score, error)
}

// ListenOptions are the rules a Listener applies.
type ListenOptions struct {
	// Floor is the p from which a species is heard; 0 means DefaultFloor.
	Floor float64
	// Allow, when set, is a hard keep or drop of species, applied to the
	// scores before the floor.
	Allow func(id string) bool
	// FloorFor, when set, is the floor for one species, where that is higher
	// than Floor (rare.go). A floor above 1 means the species is never heard.
	FloorFor func(id string) float64
	// QuietPeak turns the quiet gate on (gate.go): a window whose loudest
	// sample is below it is not scored. 0, the default, scores every window.
	QuietPeak float64
	// OnWindow, when set, is told about every window, scored or skipped.
	OnWindow func(WindowResult)
}

// WindowResult is one window.
type WindowResult struct {
	// From is the window's start, counted from the start of the sound.
	From time.Duration
	// Peak is its loudest sample before normalising.
	Peak float32
	// Skipped says the quiet gate kept it from the model.
	Skipped bool
	// Scores holds every allowed species; Hits those at or above the floor
	// (and their own floor, with FloorFor), best first. Both are empty for a
	// skipped window.
	Scores, Hits []Score
	// Took is how long the model needed.
	Took time.Duration
}

// Run is one species heard in consecutive windows.
type Run struct {
	ID string
	// From is the first window's start and To the last window's end, counted
	// from the start of the sound.
	From, To time.Duration
	// P is the best p of the run's windows.
	P float64
	// Windows is how many windows the run has, and Last the start of the last
	// of them, counted as From is. They depend on the model's Shape, so nobody
	// has to work them out from the run's length.
	Windows int
	Last    time.Duration
	// Held is set by OneOff for a run that does not count yet.
	Held bool
	// Start and End are From and To on the clock, when Feed was given times.
	Start, End time.Time
}

// Listener follows one sound, a file or a stream, and turns the windows'
// scores into runs: consecutive windows in which a species is heard are one
// run, and the first window without it ends it. It is not safe for use from
// several goroutines.
//
// A file is Feed, Feed, ..., Finish. A stream is Feed for as long as it goes,
// and Break when it stops or has a gap. After an error call Break or drop the
// Listener.
type Listener struct {
	scorer Scorer
	opt    ListenOptions
	shape  Shape
	win    *Windower
	open   map[string]*Run
	// clock is the wall time of the sound's first sample, as the latest Feed
	// puts it; zero when the caller gives no times.
	clock time.Time
}

// NewListener makes a Listener that scores with s.
func NewListener(s Scorer, o ListenOptions) *Listener {
	if o.Floor <= 0 {
		o.Floor = DefaultFloor
	}
	shape := ShapeOf(s)
	return &Listener{scorer: s, opt: o, shape: shape, win: shape.windower(), open: map[string]*Run{}}
}

// Feed takes the next samples (32 kHz mono in [-1, 1]) and returns the runs
// that closed. at is the clock time of the last of these samples, or zero for
// a file: each window is timed back from the latest one, so a camera clock
// that drifts from the box's does not add up over days.
func (l *Listener) Feed(ctx context.Context, samples []float32, at time.Time) ([]Run, error) {
	if !at.IsZero() {
		l.clock = at.Add(-duration(l.win.Total() + len(samples)))
	}
	var closed []Run
	err := l.win.Add(samples, func(start int, w []float32) error {
		return l.window(ctx, start, w, &closed)
	})
	return closed, err
}

// Finish ends a file: it scores the last window the file rules owe, closes
// every run and makes the Listener ready for another sound.
func (l *Listener) Finish(ctx context.Context) ([]Run, error) {
	var closed []Run
	total := duration(l.win.Total())
	err := l.win.Tail(func(start int, w []float32) error {
		return l.window(ctx, start, w, &closed)
	})
	closed = append(closed, l.Break()...)
	SortRuns(closed)
	// A file shorter than one window was padded: its run ends with the sound.
	for i := range closed {
		if closed[i].To > total {
			if !closed[i].End.IsZero() {
				closed[i].End = closed[i].End.Add(total - closed[i].To)
			}
			closed[i].To = total
		}
	}
	return closed, err
}

// Break ends a stream, or a stretch of it before a gap: every open run is
// closed and returned, and the next sample starts a new sound. There is no
// tail window.
func (l *Listener) Break() []Run {
	var closed []Run
	for _, r := range l.open {
		closed = append(closed, *r)
	}
	clear(l.open)
	l.win.Reset()
	l.clock = time.Time{}
	SortRuns(closed)
	return closed
}

func (l *Listener) window(ctx context.Context, start int, w []float32, closed *[]Run) error {
	res := WindowResult{From: duration(start), Peak: Peak(w)}
	if quiet(w, l.opt.QuietPeak) {
		res.Skipped = true
	} else {
		t := time.Now()
		scores, err := l.scorer.Window(ctx, w)
		if err != nil {
			return err
		}
		res.Took = time.Since(t)
		res.Scores = Filter(scores, l.opt.Allow)
		for _, s := range res.Scores {
			if s.P >= l.opt.Floor && (l.opt.FloorFor == nil || s.P >= l.opt.FloorFor(s.ID)) {
				res.Hits = append(res.Hits, s)
			}
		}
		slices.SortFunc(res.Hits, byBest)
	}

	// Every window goes through here, so a run that is not heard in this one
	// (a skipped window included) is over.
	heard := make(map[string]bool, len(res.Hits))
	to := res.From + duration(l.shape.Window)
	for _, h := range res.Hits {
		heard[h.ID] = true
		r := l.open[h.ID]
		if r == nil {
			r = &Run{ID: h.ID, From: res.From}
			if !l.clock.IsZero() {
				r.Start = l.clock.Add(res.From)
			}
			l.open[h.ID] = r
		}
		r.To, r.Last, r.P = to, res.From, max(r.P, h.P)
		r.Windows++
		if !l.clock.IsZero() {
			r.End = l.clock.Add(to)
		}
	}
	n := len(*closed)
	for id, r := range l.open {
		if !heard[id] {
			*closed = append(*closed, *r)
			delete(l.open, id)
		}
	}
	SortRuns((*closed)[n:])
	if l.opt.OnWindow != nil {
		l.opt.OnWindow(res)
	}
	return nil
}

// Duration is the length of n samples.
func Duration(n int) time.Duration { return duration(n) }

// duration is the length of n samples.
func duration(n int) time.Duration {
	return time.Duration(n/SampleRate)*time.Second + time.Duration(n%SampleRate)*time.Second/SampleRate
}

// SortRuns orders runs by start, then end, then species id.
func SortRuns(runs []Run) {
	slices.SortFunc(runs, func(a, b Run) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.ID, b.ID))
	})
}

// Cap keeps the n runs with the highest p (ties: the earlier, then by id) and
// returns them by start. LiferList stores at most MaxRuns for a recording;
// nothing here applies it by itself. runs is not changed.
func Cap(runs []Run, n int) []Run {
	out := slices.Clone(runs)
	if len(out) > n {
		slices.SortFunc(out, func(a, b Run) int {
			return cmp.Or(cmp.Compare(b.P, a.P), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.ID, b.ID))
		})
		out = out[:max(n, 0)]
	}
	SortRuns(out)
	return out
}
