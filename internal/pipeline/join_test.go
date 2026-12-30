package pipeline

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestABirdTwoWindowsShowIsOneBird(t *testing.T) {
	s := func(view int, score float64, cut bool, x0, y0, x1, y1 float64) seen {
		return seen{Detection: core.Detection{Box: core.Box{x0, y0, x1, y1}, Score: score}, view: view, cut: cut}
	}
	for name, c := range map[string]struct {
		found []seen
		keep  []int // indexes into found
	}{
		"nothing":                       {nil, nil},
		"the same box twice":            {[]seen{s(0, 0.6, false, 0, 0, 10, 10), s(1, 0.8, false, 0, 0, 10, 10)}, []int{1}},
		"IoU over a half":               {[]seen{s(0, 0.9, false, 0, 0, 10, 10), s(1, 0.8, false, 3, 0, 13, 10)}, []int{0}},
		"a little overlap":              {[]seen{s(0, 0.9, false, 0, 0, 10, 10), s(1, 0.8, false, 5, 0, 15, 10)}, []int{0, 1}},
		"a part of the bird":            {[]seen{s(0, 0.9, true, 0, 0, 4, 10), s(1, 0.5, false, 0, 0, 20, 10)}, []int{1}},
		"uncut before a higher score":   {[]seen{s(0, 0.9, true, 0, 0, 10, 10), s(1, 0.4, false, 0, 0, 11, 10)}, []int{1}},
		"both cut: the higher score":    {[]seen{s(0, 0.4, true, 0, 0, 10, 10), s(1, 0.7, true, 0, 0, 10, 10)}, []int{1}},
		"one window is never joined":    {[]seen{s(0, 0.9, false, 0, 0, 10, 10), s(0, 0.8, false, 0, 0, 10, 10)}, []int{0, 1}},
		"three windows":                 {[]seen{s(0, 0.5, false, 0, 0, 10, 10), s(1, 0.9, false, 0, 0, 10, 10), s(2, 0.7, false, 0, 0, 10, 10)}, []int{1}},
		"the order found in is kept":    {[]seen{s(0, 0.5, false, 0, 0, 10, 10), s(1, 0.9, false, 50, 0, 60, 10)}, []int{0, 1}},
		"two birds, each in two places": {[]seen{s(0, 0.9, false, 0, 0, 10, 10), s(0, 0.8, false, 30, 0, 40, 10), s(1, 0.7, false, 30, 0, 40, 10), s(1, 0.95, false, 0, 0, 10, 10)}, []int{1, 3}},
	} {
		var want []core.Detection
		for _, i := range c.keep {
			want = append(want, c.found[i].Detection)
		}
		dets, left := join(c.found)
		if !slices.Equal(dets, want) || left != len(c.found)-len(c.keep) {
			t.Errorf("%s: %+v (%d left out), want %+v", name, dets, left, want)
		}
	}
}

func TestOnlyAWindowsOwnEdgeCutsABird(t *testing.T) {
	window := core.Box{100, 0, 400, 300} // its top is the picture's
	for name, c := range map[string]struct {
		box core.Box
		cut bool
	}{
		"inside":          {core.Box{150, 50, 200, 100}, false},
		"left edge":       {core.Box{101, 50, 200, 100}, true},
		"right edge":      {core.Box{350, 50, 399, 100}, true},
		"bottom":          {core.Box{150, 250, 200, 305}, true},
		"the picture top": {core.Box{150, 0, 200, 100}, false},
	} {
		if got := cutByWindow(c.box, window, 640, 360, 2); got != c.cut {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// viewFinder gives each window its own boxes, told apart by the first byte of
// the finder picture, and counts the runs. The windows of one frame are looked
// at at the same moment, so the count is behind a lock.
type viewFinder struct {
	mu    sync.Mutex
	boxes map[byte][]core.Detection
	runs  map[byte]int
}

func (f *viewFinder) Find(_ context.Context, det []byte, _ float64) ([]core.Detection, error) {
	f.mu.Lock()
	f.runs[det[0]]++
	f.mu.Unlock()
	return f.boxes[det[0]], nil
}

func twoViews(t *testing.T, o Options, finder Finder) (*Camera, *memSink) {
	t.Helper()
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	frames := make(chan *core.Frame)
	go func() {
		defer close(frames)
		for i := 0; i < 40; i++ {
			one, two := make([]byte, core.DetSize*core.DetSize*3), make([]byte, core.DetSize*core.DetSize*3)
			one[0], two[0] = 1, 2
			frames <- &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / fps),
				W: fw, H: fh, RGB: make([]byte, fw*fh*3),
				Det: one, Scale: 2, ViewW: 400, ViewH: 400,
				More: []core.View{{Det: two, Scale: 2, OffX: 200, OffY: 100, ViewW: 400, ViewH: 400}}}
		}
	}()
	sink := newSink()
	cam := New(o, finder, colourNamer{}, sink, nil)
	if err := cam.Run(context.Background(), frames); err != nil {
		t.Fatal(err)
	}
	return cam, sink
}

func TestABoxOfTheSecondWindowIsSavedWhereItIsInTheFrame(t *testing.T) {
	f := &viewFinder{runs: map[byte]int{}, boxes: map[byte][]core.Detection{2: {{Box: core.Box{50, 60, 110, 120}, Score: 0.9}}}}
	cam, sink := twoViews(t, Options{Camera: "cam", AlwaysFind: true}, f)
	if len(sink.tracks) != 1 || len(sink.tracks[0].Shots) == 0 {
		t.Fatalf("sightings: %+v", sink.tracks)
	}
	if got, want := sink.tracks[0].Shots[0].Box, (core.Box{250, 160, 310, 220}); got != want {
		t.Errorf("saved at %v, want %v", got, want)
	}
	st := cam.Status()
	if st.FinderRuns != 80 || f.runs[1] != 40 || f.runs[2] != 40 || st.Joined != 0 {
		t.Errorf("%d finder runs (%v), %d joined", st.FinderRuns, f.runs, st.Joined)
	}
}

func TestOneBirdInTwoWindowsIsOneSighting(t *testing.T) {
	// The same place in the frame: (220,130)-(280,190).
	f := &viewFinder{runs: map[byte]int{}, boxes: map[byte][]core.Detection{
		1: {{Box: core.Box{220, 130, 280, 190}, Score: 0.8}},
		2: {{Box: core.Box{20, 30, 80, 90}, Score: 0.9}},
	}}
	cam, sink := twoViews(t, Options{Camera: "cam", AlwaysFind: true}, f)
	if st := cam.Status(); len(sink.tracks) != 1 || st.Joined != 40 || st.Boxes != 40 {
		t.Errorf("%d sightings, %d joined, %d boxes", len(sink.tracks), st.Joined, st.Boxes)
	}
}

// A bird in one window keeps the finder on that window, not on one far from it.
func TestAFollowedBirdKeepsOnlyTheWindowsNearItAtWork(t *testing.T) {
	// The first window shows (0,0)-(200,200); the second starts at (200,100).
	f := &viewFinder{runs: map[byte]int{}, boxes: map[byte][]core.Detection{1: {{Box: core.Box{10, 10, 60, 60}, Score: 0.9}}}}
	twoViews(t, Options{Camera: "cam", IdleEvery: time.Hour}, f)
	// Nothing moves: after warm-up the second window is left alone, the first
	// goes on because its bird is followed.
	if f.runs[1] != 40 || f.runs[2] >= 20 {
		t.Errorf("finder runs by window: %v", f.runs)
	}
}
