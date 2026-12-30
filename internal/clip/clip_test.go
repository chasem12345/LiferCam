package clip

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/hires"
)

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.b.Write(p) }
func (b *buffer) String() string              { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func TestAVisitNeverWaitsAndAFullQueueSkipsItWithOneLine(t *testing.T) {
	var logs buffer
	started, release := make(chan struct{}, 8), make(chan struct{})
	var saved []string
	w := Start(Options{Queue: 1, Log: slog.New(slog.NewTextHandler(&logs, nil)),
		On: func() bool { return true },
		Cut: func(context.Context, time.Time, time.Time, time.Time) (string, func(), error) {
			started <- struct{}{}
			<-release
			return "f", func() {}, nil
		},
		Save: func(v core.Visit, _ string) error { saved = append(saved, v.ID); return nil },
	})
	w.Visit(core.Visit{ID: "a"})
	<-started
	w.Visit(core.Visit{ID: "b"}) // waits
	w.Visit(core.Visit{ID: "c"}) // no room
	close(release)
	w.Close() // finishes what waits
	if strings.Join(saved, " ") != "a b" {
		t.Errorf("saved %v", saved)
	}
	if n := strings.Count(logs.String(), "too many clips are waiting"); n != 1 {
		t.Errorf("%d lines about the skipped clip:\n%s", n, logs.String())
	}
	w.Visit(core.Visit{ID: "d"}) // after Close: nothing happens
	w.Close()
}

func TestABusyMorningsBurstFitsTheDefaultQueue(t *testing.T) {
	// 28 Dec, 7 am: with room for 8, three visits of a burst got no clip.
	var logs buffer
	started, release := make(chan struct{}, 1), make(chan struct{})
	var mu sync.Mutex
	saved := 0
	w := Start(Options{Log: slog.New(slog.NewTextHandler(&logs, nil)),
		On: func() bool { return true },
		Cut: func(context.Context, time.Time, time.Time, time.Time) (string, func(), error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return "f", func() {}, nil
		},
		Save: func(core.Visit, string) error { mu.Lock(); saved++; mu.Unlock(); return nil },
	})
	w.Visit(core.Visit{ID: "first"})
	<-started
	for i := range 40 {
		w.Visit(core.Visit{ID: string(rune('a' + i))})
	}
	close(release)
	w.Close()
	if strings.Contains(logs.String(), "too many clips are waiting") {
		t.Errorf("a burst of 41 visits lost clips:\n%s", logs.String())
	}
	if saved != 41 {
		t.Errorf("%d clips saved, want 41", saved)
	}
}

func TestAFailedCutSaysSoOnceAndNoClipIsNotAFailure(t *testing.T) {
	var logs buffer
	removed, on := 0, false
	w := Start(Options{Log: slog.New(slog.NewTextHandler(&logs, nil)),
		On: func() bool { return on },
		Cut: func(_ context.Context, start, _, _ time.Time) (string, func(), error) {
			switch start.Unix() {
			case 1:
				return "", nil, hires.ErrNoClip
			case 2:
				return "", nil, errors.New("disk full")
			}
			return "f", func() { removed++ }, nil
		},
		Save: func(core.Visit, string) error { return nil },
	})
	w.Visit(core.Visit{ID: "off", Start: time.Unix(2, 0)}) // clips are off
	on = true
	for i, id := range []string{"none", "bad", "good"} {
		w.Visit(core.Visit{ID: id, Start: time.Unix(int64(i+1), 0)})
	}
	w.Close()
	if removed != 1 {
		t.Errorf("the cut's files were removed %d times", removed)
	}
	if got := logs.String(); strings.Count(got, "level=") != 1 || !strings.Contains(got, "visit=bad") {
		t.Errorf("the log:\n%s", got)
	}
}

func TestCloseStopsACutThatTakesTooLong(t *testing.T) {
	w := Start(Options{Drain: 50 * time.Millisecond, On: func() bool { return true },
		Cut: func(ctx context.Context, _, _, _ time.Time) (string, func(), error) {
			<-ctx.Done()
			return "", nil, ctx.Err()
		},
		Log: slog.New(slog.NewTextHandler(&buffer{}, nil)),
	})
	w.Visit(core.Visit{ID: "a"})
	w.Visit(core.Visit{ID: "b"})
	done := make(chan struct{})
	go func() { w.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
}
