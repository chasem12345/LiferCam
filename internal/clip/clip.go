// Package clip cuts a short video clip of each visit, one at a time and out of
// the way: whoever reports a visit never waits for it.
package clip

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/hires"
)

// Options are one camera's clip worker.
type Options struct {
	// Cut writes the clip of a visit and returns its path and what removes it
	// again: hires.Ring.Cut.
	Cut func(ctx context.Context, start, end, best time.Time) (path string, done func(), err error)
	// Save takes the finished file for the visit (store.SaveClip).
	Save func(v core.Visit, path string) error
	// On says whether clips are wanted now.
	On  func() bool
	Log *slog.Logger

	// Queue is how many visits may wait (64, as many as may wait for the
	// namer). Busy mornings close visits in bursts: with 8, three visits on
	// 28 Dec got no clip. One that waits so long that its stretch has left the
	// ring gets none either (hires.ErrNoClip), without a warning.
	Queue int
	Drain time.Duration // how long Close lets the waiting ones finish (15 s)
}

// Worker cuts the clips of one camera's visits.
type Worker struct {
	o      Options
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	queue  chan core.Visit
	closed bool
}

// Start makes a worker and sets it going.
func Start(o Options) *Worker {
	if o.Queue <= 0 {
		o.Queue = 64
	}
	if o.Drain <= 0 {
		o.Drain = 15 * time.Second
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Worker{o: o, cancel: cancel, done: make(chan struct{}), queue: make(chan core.Visit, o.Queue)}
	go w.run(ctx)
	return w
}

// Visit asks for the clip of a visit that has closed. It never waits: when too
// many visits are waiting already, this one gets no clip.
func (w *Worker) Visit(v core.Visit) {
	if !w.o.On() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	select {
	case w.queue <- v:
	default:
		w.o.Log.Warn("too many clips are waiting; this visit gets none", "visit", v.ID)
	}
}

// Close finishes the clips that are waiting, for no longer than Drain, and
// returns once the worker has stopped.
func (w *Worker) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
	t := time.AfterFunc(w.o.Drain, w.cancel)
	<-w.done
	t.Stop()
	w.cancel()
}

func (w *Worker) run(ctx context.Context) {
	defer close(w.done)
	for v := range w.queue {
		if ctx.Err() != nil {
			continue // out of time: the rest get no clip
		}
		if err := w.one(ctx, v); err != nil && !errors.Is(err, hires.ErrNoClip) {
			w.o.Log.Warn("a visit's clip could not be made", "visit", v.ID, "error", err)
		}
	}
}

func (w *Worker) one(ctx context.Context, v core.Visit) error {
	path, done, err := w.o.Cut(ctx, v.Start, v.End, v.Best.Time)
	if err != nil {
		return err
	}
	defer done()
	return w.o.Save(v, path)
}
