package listen

import (
	"context"
	"encoding/binary"
	"sync"
	"testing"
	"time"

	"lifercam/internal/sound"
)

// loudness hears a wren in every window whose newest sample is loud, as surely
// as that sample is loud.
type loudness struct{}

func (loudness) Window(_ context.Context, s []float32) ([]sound.Score, error) {
	return []sound.Score{{ID: "wren", P: float64(s[len(s)-1])}}, nil
}
func (loudness) Close() {}

// level is n hops of 2.5 s with every sample the same.
func level(n int, v int16) []byte {
	b := make([]byte, n*hopBytes)
	for i := 0; i < len(b); i += 2 {
		binary.LittleEndian.PutUint16(b[i:], uint16(v))
	}
	return b
}

const quiet, bird, best = 0, 0x4000, 0x6000 // 0, 0.5 and 0.75 of full

// keeping is a rig that collects the sound of each run.
type keeping struct {
	*rig
	mu    sync.Mutex
	sound [][]int16
	e     *Ear
	sent  int // hops sent to the stream in use
	total int64
}

func newKeeping(t *testing.T) (*keeping, *fakeStream) {
	k := &keeping{}
	k.rig = newRig(t, func(o *Options) {
		o.Load = func(string) (Model, error) { return loudness{}, nil }
		o.Keep = func(_ context.Context, _ string, _ sound.Run, pcm []int16) error {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.sound = append(k.sound, pcm)
			return nil
		}
		o.GapAfter = time.Minute
	})
	k.e = k.open()
	return k, k.next()
}

// play sends n hops one at a time, waiting for each to be scored, as sound that
// comes at its own pace would be.
func (k *keeping) play(s *fakeStream, n int, v int16) {
	k.t.Helper()
	for range n {
		send(s, level(1, v))
		k.sent++
		if k.sent > 1 {
			k.total++
		}
		eventually(k.t, "the window is scored", func() bool { return k.e.Health().Windows == k.total })
	}
}

func (k *keeping) got(n int) [][]int16 {
	k.t.Helper()
	eventually(k.t, "the sound is kept", func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return len(k.sound) >= n
	})
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sound
}

// is checks a clip: its length in seconds and what is at some moments of it.
func is(t *testing.T, pcm []int16, seconds float64, at map[float64]int16) {
	t.Helper()
	if want := int(seconds * sound.SampleRate); len(pcm) != want {
		t.Fatalf("%d samples (%.2f s), want %.2f s", len(pcm), float64(len(pcm))/sound.SampleRate, seconds)
	}
	for sec, v := range at {
		if got := pcm[int(sec*sound.SampleRate)]; got != v {
			t.Errorf("at %.3f s the sample is %#x, want %#x", sec, got, v)
		}
	}
}

func TestTheSoundOfARunHasASecondBeforeAndAfter(t *testing.T) {
	k, s := newKeeping(t)
	k.play(s, 2, quiet)
	k.play(s, 2, bird)
	k.play(s, 1, quiet)
	// The run is from 2.5 s to 10 s: the clip from 1.5 s to 11 s, with the bird
	// from 5 s to 10 s of the stream.
	is(t, k.got(1)[0], 9.5, map[float64]int16{0: quiet, 3.4999: quiet, 3.5: bird, 8.4999: bird, 8.5: quiet})
}

func TestARunAtTheVeryStartHasNothingBeforeIt(t *testing.T) {
	k, s := newKeeping(t)
	k.play(s, 2, bird)
	k.play(s, 1, quiet)
	is(t, k.got(1)[0], 6, map[float64]int16{0: bird, 4.9999: bird, 5: quiet})
}

func TestABreakMidRunKeepsWhatThereIsAndNoSoundOfTheNextStream(t *testing.T) {
	k, s := newKeeping(t)
	k.play(s, 2, quiet)
	k.play(s, 3, bird)
	close(s.ch)
	// From 1.5 s to the end of the stream at 12.5 s.
	is(t, k.got(1)[0], 11, map[float64]int16{0: quiet, 3.5: bird, 10.999: bird})
	s = k.next()
	k.sent = 0
	k.play(s, 2, bird)
	k.play(s, 1, quiet)
	// None of the stream before is put in front of it.
	is(t, k.got(2)[1], 6, map[float64]int16{0: bird, 5: quiet})
}

func TestALongRunKeepsTwentySecondsAroundItsBestWindow(t *testing.T) {
	// 30 hops are 75 s, far more than is held. The best window is the one that
	// ends with hop number `at`, and its middle is at `at` x 2.5 s; hop `at`
	// starts there.
	for _, c := range []struct {
		name   string
		at     int
		offset float64 // where hop `at` starts in the clip
	}{
		{"early, set aside before it is written over", 8, 10},
		{"in the middle", 15, 10},
		{"at the very start", 1, 2.5},
		{"at the very end", 29, 16.5},
	} {
		t.Run(c.name, func(t *testing.T) {
			k, s := newKeeping(t)
			k.play(s, c.at, bird)
			k.play(s, 1, best)
			k.play(s, 29-c.at, bird)
			k.play(s, 1, quiet)
			is(t, k.got(1)[0], 20, map[float64]int16{c.offset: best, c.offset + 2.4999: best, c.offset - 0.001: bird, 0: bird})
		})
	}
}

func TestSoundThatCannotBeWrittenInTimeIsSkippedNotWaitedFor(t *testing.T) {
	gate := make(chan struct{})
	var mu sync.Mutex
	n := 0
	h := New(Options{Dir: t.TempDir(), Keep: func(context.Context, string, sound.Run, []int16) error {
		<-gate
		mu.Lock()
		defer mu.Unlock()
		n++
		return nil
	}, Save: func(string, []sound.Run) error { return nil }})
	e := &Ear{h: h, sounds: runSound{open: map[string]*openRun{}}}
	e.sounds.ring.add(level(4, bird))
	run := sound.Run{ID: "wren", To: 5 * time.Second, Start: time.Now()}
	for range keepQueue + 5 {
		e.sounds.open["wren"] = &openRun{}
		h.keepRuns(e, []sound.Run{run}, true) // returns though nothing is written
	}
	// A run that could not be saved gets no sound.
	e.sounds.open["wren"] = &openRun{}
	h.keepRuns(e, []sound.Run{run}, false)
	close(gate)
	h.Close()
	if n < keepQueue || n > keepQueue+1 {
		t.Errorf("%d written, want the queue's %d and at most the one in hand", n, keepQueue)
	}
}
