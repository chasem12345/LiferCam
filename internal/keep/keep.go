// Package keep looks after the room the pictures and clips take: it clears old
// ones now and then, by the owner's settings, and measures what is used and
// free.
package keep

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"lifercam/internal/store"
)

// Store is what Runner needs: what store.Store is.
type Store interface {
	ClearOldPictures(ctx context.Context, before time.Time) (store.Cleared, error)
	ClearClips(ctx context.Context, before time.Time, maxBytes int64) (store.ClearedClips, error)
	ClearUnnamed(ctx context.Context, before time.Time) (store.ClearedUnnamed, error)
}

// Runner clears old pictures and clips shortly after it starts and then once an hour.
type Runner struct {
	Store Store
	// Days is the setting in force, read each time: 0 keeps everything.
	Days func() int
	// Unnamed is the days every picture and clip of a bird that was not named
	// is kept, read each time: 0 means no rule of its own. May be nil.
	Unnamed func() int
	// Clips is the clip settings in force: the most gigabytes all clips may
	// take and the days they are kept (0: no limit by age). Nil leaves clips
	// alone.
	Clips func() (maxGB float64, days int)
	Meter *Meter // told when pictures were cleared; may be nil
	Log   *slog.Logger

	Delay, Every time.Duration    // 1 minute and 1 hour when zero
	Now          func() time.Time // time.Now when nil
}

// Start runs the clearing until ctx ends or the function returned is called.
// That function returns once the clearing has stopped.
func (r *Runner) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.run(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (r *Runner) run(ctx context.Context) {
	wait, every := r.Delay, r.Every
	if wait <= 0 {
		wait = time.Minute
	}
	if every <= 0 {
		every = time.Hour
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Once(ctx)
			t.Reset(every)
		}
	}
}

// Once clears what the settings no longer allow.
func (r *Runner) Once(ctx context.Context) {
	r.unnamed(ctx)
	r.pictures(ctx)
	r.clips(ctx)
}

func (r *Runner) unnamed(ctx context.Context) {
	if r.Unnamed == nil {
		return
	}
	days := r.Unnamed()
	if days <= 0 {
		return
	}
	c, err := r.Store.ClearUnnamed(ctx, r.now().Add(-time.Duration(days)*24*time.Hour))
	if c.Pictures > 0 || c.Clips > 0 {
		if r.Meter != nil {
			r.Meter.Forget()
		}
		r.Log.Info(fmt.Sprintf("cleared %s and %s of birds that were not named, older than %s (%s)",
			count(c.Pictures, "picture"), count(c.Clips, "clip"), count(days, "day"), Size(c.Bytes+c.ClipBytes)))
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		r.Log.Warn("pictures and clips of birds that were not named could not all be cleared", "error", err)
	}
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) clips(ctx context.Context) {
	if r.Clips == nil {
		return
	}
	maxGB, days := r.Clips()
	var before time.Time
	if days > 0 {
		before = r.now().Add(-time.Duration(days) * 24 * time.Hour)
	}
	c, err := r.Store.ClearClips(ctx, before, int64(maxGB*1e9))
	if c.Old > 0 {
		r.Log.Info(fmt.Sprintf("cleared %s older than %s (%s)", count(c.Old, "clip"), count(days, "day"), Size(c.OldBytes)))
	}
	if c.Over > 0 {
		r.Log.Info(fmt.Sprintf("cleared %s to stay under %s GB (%s)", count(c.Over, "clip"), strconv.FormatFloat(maxGB, 'f', -1, 64), Size(c.OverBytes)))
	}
	if c.KeptOver {
		r.Log.Info(fmt.Sprintf("kept clips take more than the limit of %s GB", strconv.FormatFloat(maxGB, 'f', -1, 64)))
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		r.Log.Warn("clips could not all be cleared", "error", err)
	}
}

func (r *Runner) pictures(ctx context.Context) {
	days := r.Days()
	if days <= 0 {
		return
	}
	c, err := r.Store.ClearOldPictures(ctx, r.now().Add(-time.Duration(days)*24*time.Hour))
	if c.Pictures > 0 {
		if r.Meter != nil {
			r.Meter.Forget()
		}
		r.Log.Info(fmt.Sprintf("cleared %s older than %s (%s)", count(c.Pictures, "picture"), count(days, "day"), Size(c.Bytes)))
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		r.Log.Warn("old pictures could not all be cleared", "error", err)
	}
}

// count writes a number with its thing: "1 day", "1,234 pictures".
func count(n int, one string) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n != 1 {
		one += "s"
	}
	return s + " " + one
}

// Size writes a number of bytes in MB or GB.
func Size(n int64) string {
	switch {
	case n <= 0:
		return "0 MB"
	case n < 1_000_000:
		return "under 1 MB"
	case n < 1_000_000_000:
		return strconv.FormatInt(n/1_000_000, 10) + " MB"
	}
	return strconv.FormatFloat(float64(n)/1e9, 'f', 1, 64) + " GB"
}
