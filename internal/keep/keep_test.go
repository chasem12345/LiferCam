package keep

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

type fakeStore struct {
	cleared store.Cleared
	asked   chan time.Time
	clips   store.ClearedClips
	before  time.Time
	max     int64

	unnamed       store.ClearedUnnamed
	unnamedBefore time.Time
}

func (f *fakeStore) ClearUnnamed(_ context.Context, before time.Time) (store.ClearedUnnamed, error) {
	f.unnamedBefore = before
	return f.unnamed, nil
}

func (f *fakeStore) ClearClips(_ context.Context, before time.Time, max int64) (store.ClearedClips, error) {
	f.before, f.max = before, max
	return f.clips, nil
}

func (f *fakeStore) ClearOldPictures(_ context.Context, before time.Time) (store.Cleared, error) {
	f.asked <- before
	return f.cleared, nil
}

func TestOneLineSaysWhatWasCleared(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	st := &fakeStore{cleared: store.Cleared{Pictures: 1234, Bytes: 512_000_000}, asked: make(chan time.Time, 1)}
	var out bytes.Buffer
	r := &Runner{Store: st, Days: func() int { return 14 }, Log: slog.New(slog.NewTextHandler(&out, nil)), Now: func() time.Time { return now }}
	r.Once(context.Background())
	if got := <-st.asked; !got.Equal(now.AddDate(0, 0, -14)) {
		t.Errorf("cleared before %v", got)
	}
	if want := "cleared 1,234 pictures older than 14 days (512 MB)"; !strings.Contains(out.String(), want) {
		t.Errorf("log %q lacks %q", out.String(), want)
	}
	out.Reset()
	st.cleared = store.Cleared{}
	r.Once(context.Background())
	<-st.asked
	if out.Len() != 0 {
		t.Errorf("nothing cleared, but it logged %q", out.String())
	}
}

func TestClipsAreClearedEvenWhenEveryPictureIsKept(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	st := &fakeStore{clips: store.ClearedClips{Old: 2, OldBytes: 40_000_000, Over: 1, OverBytes: 20_000_000}, asked: make(chan time.Time, 1)}
	var out bytes.Buffer
	days := 7
	r := &Runner{Store: st, Days: func() int { return 0 }, Clips: func() (float64, int) { return 20, days },
		Log: slog.New(slog.NewTextHandler(&out, nil)), Now: func() time.Time { return now }}
	r.Once(context.Background())
	if len(st.asked) != 0 || !st.before.Equal(now.AddDate(0, 0, -7)) || st.max != 20e9 {
		t.Errorf("asked before %v, at most %d", st.before, st.max)
	}
	for _, want := range []string{"cleared 2 clips older than 7 days (40 MB)", "cleared 1 clip to stay under 20 GB (20 MB)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log %q lacks %q", out.String(), want)
		}
	}
	days, st.clips = 0, store.ClearedClips{}
	out.Reset()
	r.Once(context.Background())
	if !st.before.IsZero() || out.Len() != 0 {
		t.Errorf("no limit by age: before %v, log %q", st.before, out.String())
	}
}

func TestTheRuleForBirdsNotNamedIsOffUntilSet(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	st := &fakeStore{unnamed: store.ClearedUnnamed{Pictures: 12, Clips: 1, Bytes: 4_000_000, ClipBytes: 6_000_000}, asked: make(chan time.Time, 1)}
	var out bytes.Buffer
	days := 0
	r := &Runner{Store: st, Days: func() int { return 0 }, Unnamed: func() int { return days },
		Log: slog.New(slog.NewTextHandler(&out, nil)), Now: func() time.Time { return now }}
	r.Once(context.Background())
	if !st.unnamedBefore.IsZero() || out.Len() != 0 {
		t.Errorf("off, but asked before %v, log %q", st.unnamedBefore, out.String())
	}
	days = 3
	r.Once(context.Background())
	if want := "cleared 12 pictures and 1 clip of birds that were not named, older than 3 days (10 MB)"; !st.unnamedBefore.Equal(now.AddDate(0, 0, -3)) || !strings.Contains(out.String(), want) {
		t.Errorf("before %v, log %q", st.unnamedBefore, out.String())
	}
}

func TestOneLineSaysKeptClipsAreOverTheLimit(t *testing.T) {
	st := &fakeStore{clips: store.ClearedClips{KeptOver: true}, asked: make(chan time.Time, 1)}
	var out bytes.Buffer
	r := &Runner{Store: st, Days: func() int { return 0 }, Clips: func() (float64, int) { return 5, 0 }, Log: slog.New(slog.NewTextHandler(&out, nil))}
	r.Once(context.Background())
	if strings.Count(out.String(), "kept clips take more than the limit of 5 GB") != 1 || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("log %q", out.String())
	}
}

func TestKeepingEverythingClearsNothing(t *testing.T) {
	st := &fakeStore{asked: make(chan time.Time, 1)}
	r := &Runner{Store: st, Days: func() int { return 0 }, Log: slog.Default()}
	r.Once(context.Background())
	if len(st.asked) != 0 {
		t.Error("the store was asked to clear")
	}
}

func TestTheSettingIsReadEachTimeAndStopEnds(t *testing.T) {
	st := &fakeStore{asked: make(chan time.Time)}
	days := make(chan int, 3)
	days <- 0 // the first time nothing is asked for
	days <- 1
	r := &Runner{Store: st, Days: func() int {
		select {
		case d := <-days:
			return d
		default:
			return 0
		}
	}, Log: slog.Default(), Delay: time.Millisecond, Every: time.Millisecond}
	stop := r.Start(context.Background())
	select {
	case <-st.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("a later setting was not read")
	}
	stop()
}

func TestSizesAreWrittenPlainly(t *testing.T) {
	for n, want := range map[int64]string{0: "0 MB", 10: "under 1 MB", 38_000_000: "38 MB", 1_250_000_000: "1.2 GB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestTheSizeIsRememberedUntilForgotten(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, n int) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/clip-1.mp4", 1000) // clips are counted by the store, not here
	write("a/b/1.jpg", 100)
	now := time.Now()
	m := NewMeter(dir)
	m.now = func() time.Time { return now }
	used := func(want int64) {
		t.Helper()
		if got, ok := m.Used(); !ok || got != want {
			t.Errorf("used %d %v, want %d", got, ok, want)
		}
	}
	used(100)
	write("a/2.jpg", 50)
	used(100)
	m.Forget()
	used(150)
	write("3.jpg", 1)
	now = now.Add(meterFor)
	used(151)
	if free, ok := m.Free(); runtime.GOOS == "linux" && (!ok || free <= 0) {
		t.Errorf("free %d %v", free, ok)
	}
}

func TestTheSoundsOfHeardBirdsAreNotCountedAsPictures(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"t000001-0.jpg", "heard-1766570000000-wren.m4a", "heard-1766570000000-wren.png"} {
		if err := os.WriteFile(filepath.Join(dir, f), make([]byte, 100), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if used, ok := NewMeter(dir).Used(); !ok || used != 100 {
		t.Errorf("pictures use %d, %v", used, ok)
	}
}
