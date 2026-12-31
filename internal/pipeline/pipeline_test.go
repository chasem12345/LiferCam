package pipeline

import (
	"context"
	"encoding/binary"
	"image"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/core"
)

const (
	fw, fh = 640, 360
	fps    = 5
)

// bird is a scripted bird: where it is on each frame it is present in.
type bird struct {
	from, to int // frames, inclusive
	x, y     float64
	size     float64
	rgb      [3]byte
	still    bool
}

func (b bird) box(i int) core.Box {
	x := b.x
	if !b.still {
		x += float64(i-b.from) * 3 // drifts right, 3 px a frame
	}
	return core.Box{x, b.y, x + b.size, b.y + b.size}
}

// scriptFinder returns the scripted birds for the frame whose number is
// written in the first bytes of its finder picture.
type scriptFinder struct {
	birds []bird
	mu    sync.Mutex
	runs  int
}

func (s *scriptFinder) Find(_ context.Context, det []byte, _ float64) ([]core.Detection, error) {
	i := int(binary.LittleEndian.Uint32(det))
	s.mu.Lock()
	s.runs++
	s.mu.Unlock()
	var out []core.Detection
	for _, b := range s.birds {
		if i >= b.from && i <= b.to {
			out = append(out, core.Detection{Box: b.box(i), Score: 0.9})
		}
	}
	return out, nil
}

// colourNamer names a bird by the colour in the middle of its first crop.
type colourNamer struct{}

func (colourNamer) Name(_ context.Context, crops []*image.RGBA) ([]core.Candidate, error) {
	c := crops[0]
	b := c.Bounds()
	px := c.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
	switch {
	case px.R > 200 && px.B < 50:
		return []core.Candidate{{ID: "red", P: 0.95}, {ID: "blue", P: 0.05}}, nil
	case px.B > 200 && px.R < 50:
		return []core.Candidate{{ID: "blue", P: 0.9}}, nil
	case px.G > 200 && px.R < 50:
		// Over the naming bar, under the first-sighting bar.
		return []core.Candidate{{ID: "green", P: 0.6}}, nil
	}
	return []core.Candidate{{ID: "grey", P: 0.3}}, nil
}

type memSink struct {
	mu     sync.Mutex
	tracks []core.Track
	notes  map[int64]string
	visits map[string]core.Visit
	closed map[string]bool
	order  []string // "t<id>" and "v<id>" as they were saved
}

func newSink() *memSink {
	return &memSink{notes: map[int64]string{}, visits: map[string]core.Visit{}, closed: map[string]bool{}}
}

func (s *memSink) Track(tr core.Track, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracks = append(s.tracks, tr)
	s.notes[tr.ID] = note
	return nil
}

func (s *memSink) Visit(v core.Visit, closed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed[v.ID] {
		panic("a closed visit was saved again: " + v.ID)
	}
	s.visits[v.ID] = v
	s.closed[v.ID] = closed
	return nil
}

// play runs n frames of the script through a pipeline and returns what it saved.
func play(t *testing.T, n int, birds []bird, o Options) (*memSink, *scriptFinder, *Camera) {
	t.Helper()
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	frames := make(chan *core.Frame)
	go func() {
		defer close(frames)
		for i := 0; i < n; i++ {
			f := &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / fps),
				W: fw, H: fh, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3), Scale: 1}
			for p := range f.RGB {
				f.RGB[p] = 90
			}
			for _, b := range birds {
				if i < b.from || i > b.to {
					continue
				}
				bx := b.box(i)
				for y := int(bx[1]); y < int(bx[3]) && y < fh; y++ {
					for x := int(bx[0]); x < int(bx[2]) && x < fw; x++ {
						copy(f.RGB[(y*fw+x)*3:], b.rgb[:])
					}
				}
			}
			binary.LittleEndian.PutUint32(f.Det, uint32(i))
			frames <- f
		}
	}()
	o.Camera, o.AlwaysFind = "cam", true
	sink, finder := newSink(), &scriptFinder{birds: birds}
	cam := New(o, finder, colourNamer{}, sink, nil)
	if err := cam.Run(context.Background(), frames); err != nil {
		t.Fatal(err)
	}
	return sink, finder, cam
}

var (
	red   = [3]byte{255, 0, 0}
	blue  = [3]byte{0, 0, 255}
	grey  = [3]byte{128, 128, 128}
	green = [3]byte{0, 255, 0}
)

func TestOneBirdTwoSightingsOneVisit(t *testing.T) {
	// A red bird for 10 s, away for 10 s, back for 5 s; a blue one overlaps the
	// start. Then a minute of nothing.
	sink, finder, cam := play(t, 500, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red},
		{from: 100, to: 124, x: 300, y: 150, size: 60, rgb: red},
		{from: 10, to: 30, x: 400, y: 40, size: 50, rgb: blue},
	}, Options{})

	if finder.runs != 500 {
		t.Errorf("the finder ran on %d frames, want every one of 500", finder.runs)
	}
	if len(sink.tracks) != 3 {
		t.Fatalf("%d sightings saved, want 3", len(sink.tracks))
	}
	bySpecies := map[string][]core.Visit{}
	for id, v := range sink.visits {
		if !sink.closed[id] {
			t.Errorf("visit %s was left open", id)
		}
		bySpecies[v.Species] = append(bySpecies[v.Species], v)
	}
	if len(bySpecies["red"]) != 1 || len(bySpecies["blue"]) != 1 || len(sink.visits) != 2 {
		t.Fatalf("visits: %+v", sink.visits)
	}
	r := bySpecies["red"][0]
	if len(r.Tracks) != 2 || r.Count != 1 {
		t.Errorf("the red visit has %d sightings and count %d, want 2 and 1", len(r.Tracks), r.Count)
	}
	if got := r.End.Sub(r.Start).Round(time.Second); got != 25*time.Second {
		t.Errorf("the red visit lasted %v, want about 25 s", got)
	}
	if r.Best.Crop == nil {
		t.Error("the red visit has no picture")
	}
	for _, tr := range sink.tracks {
		if len(tr.Shots) == 0 || tr.Species == "" || sink.notes[tr.ID] != "" {
			t.Errorf("sighting %d: %d pictures, species %q, note %q", tr.ID, len(tr.Shots), tr.Species, sink.notes[tr.ID])
		}
	}
	s := cam.Status()
	if s.Frames != 500 || s.Sightings != 3 || s.Named != 3 || s.Visits != 2 || s.Waiting != 0 || s.Errors != 0 {
		t.Errorf("figures: %+v", s)
	}
}

func TestVisitsSplitAfterTheGap(t *testing.T) {
	// The same bird 45 s apart is two visits (the gap is 30 s).
	sink, _, _ := play(t, 600, []bird{
		{from: 0, to: 24, x: 50, y: 100, size: 60, rgb: red},
		{from: 250, to: 274, x: 50, y: 100, size: 60, rgb: red},
	}, Options{})
	if len(sink.visits) != 2 {
		t.Fatalf("%d visits, want 2: %+v", len(sink.visits), sink.visits)
	}
}

func TestUnnamedBirdBecomesAnUnknownVisit(t *testing.T) {
	sink, _, _ := play(t, 300, []bird{{from: 0, to: 24, x: 50, y: 100, size: 60, rgb: grey}}, Options{})
	if len(sink.tracks) != 1 || sink.tracks[0].Species != "" || len(sink.tracks[0].Candidates) != 1 {
		t.Fatalf("sighting: %+v", sink.tracks)
	}
	if len(sink.visits) != 1 {
		t.Fatalf("%d visits, want 1", len(sink.visits))
	}
	for _, v := range sink.visits {
		if v.Species != "" {
			t.Errorf("the visit is named %q, want unknown", v.Species)
		}
	}
}

func TestSomethingThatNeverMovesIsNotAVisitor(t *testing.T) {
	// A "bird" that sits perfectly still for 4 minutes with the limits pulled
	// in: marked still after 60 s, ignored when it lasted 2 minutes or more.
	o := Options{StillIgnoreAfter: 2 * time.Minute}
	o.Track.StillAfter = time.Minute
	sink, _, _ := play(t, 4*60*fps+100, []bird{{from: 0, to: 4 * 60 * fps, x: 50, y: 100, size: 60, rgb: red, still: true}}, o)
	if len(sink.tracks) != 1 {
		t.Fatalf("%d sightings, want 1", len(sink.tracks))
	}
	if note := sink.notes[sink.tracks[0].ID]; note != "never moved" {
		t.Errorf("note %q, want \"never moved\"", note)
	}
	if len(sink.visits) != 0 {
		t.Errorf("%d visits, want none", len(sink.visits))
	}
}

func TestTinyBoxesAreDropped(t *testing.T) {
	sink, _, _ := play(t, 100, []bird{{from: 0, to: 40, x: 50, y: 100, size: 12, rgb: red}}, Options{})
	if len(sink.tracks) != 0 {
		t.Errorf("%d sightings from a 12 px box, want none", len(sink.tracks))
	}
}

func TestStoppingKeepsWhatWasSeen(t *testing.T) {
	// The context ends while a bird is in view: it is still named and saved.
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	frames := make(chan *core.Frame)
	b := bird{from: 0, to: 1000, x: 50, y: 100, size: 60, rgb: red}
	go func() {
		for i := 0; ; i++ {
			f := &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / fps),
				W: fw, H: fh, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3), Scale: 1}
			bx := b.box(i)
			for y := int(bx[1]); y < int(bx[3]); y++ {
				for x := int(bx[0]); x < int(bx[2]) && x < fw; x++ {
					copy(f.RGB[(y*fw+x)*3:], b.rgb[:])
				}
			}
			binary.LittleEndian.PutUint32(f.Det, uint32(i))
			if i == 30 {
				cancel()
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	sink := newSink()
	cam := New(Options{Camera: "cam", AlwaysFind: true}, &scriptFinder{birds: []bird{b}}, colourNamer{}, sink, nil)
	if err := cam.Run(ctx, frames); err != nil {
		t.Fatal(err)
	}
	if len(sink.tracks) != 1 || sink.tracks[0].Species != "red" || len(sink.visits) != 1 {
		t.Fatalf("after stopping: %d sightings, %d visits", len(sink.tracks), len(sink.visits))
	}
}

// species lists what each saved sighting was named, in the order they began.
func species(s *memSink) []string {
	trs := append([]core.Track(nil), s.tracks...)
	sort.Slice(trs, func(i, j int) bool { return trs[i].Start.Before(trs[j].Start) })
	out := make([]string, len(trs))
	for i, tr := range trs {
		out[i] = tr.Species
	}
	return out
}

func TestASpeciesNeedsOneClearSightingFirst(t *testing.T) {
	// Red for under a second, then for 5 s, then for under a second again. The
	// first is too brief to name a species never seen here; the second is a
	// clear sighting; after it a brief one is named too.
	sink, _, cam := play(t, 600, []bird{
		{from: 0, to: 3, x: 50, y: 100, size: 60, rgb: red},
		{from: 200, to: 224, x: 50, y: 100, size: 60, rgb: red},
		{from: 400, to: 403, x: 50, y: 100, size: 60, rgb: red},
	}, Options{})
	if got := species(sink); len(got) != 3 || got[0] != "" || got[1] != "red" || got[2] != "red" {
		t.Fatalf("named %q, want [\"\" red red]", got)
	}
	// The one held back keeps its guess, and is in an unknown visit.
	for _, tr := range sink.tracks {
		if tr.Species == "" && (len(tr.Candidates) == 0 || tr.Candidates[0].ID != "red" || sink.notes[tr.ID] != "") {
			t.Errorf("the held-back sighting: candidates %+v, note %q", tr.Candidates, sink.notes[tr.ID])
		}
	}
	if s := cam.Status(); s.Held != 1 || s.Named != 2 {
		t.Errorf("held %d named %d, want 1 and 2", s.Held, s.Named)
	}
}

func TestAWeakGuessNeverMakesARegular(t *testing.T) {
	// Green is guessed at 0.6 however long it stays: never named on its own.
	sink, _, cam := play(t, 600, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green},
		{from: 300, to: 349, x: 50, y: 100, size: 60, rgb: green},
	}, Options{})
	if got := species(sink); len(got) != 2 || got[0] != "" || got[1] != "" {
		t.Fatalf("named %q, want both unnamed", got)
	}
	if s := cam.Status(); s.Held != 2 {
		t.Errorf("held %d, want 2", s.Held)
	}
}

func TestARegularFromBeforeIsNamedAtOnce(t *testing.T) {
	// The same weak green and brief red, at a camera where both cleared the bar
	// on an earlier day.
	sink, _, cam := play(t, 300, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green},
		{from: 100, to: 103, x: 300, y: 100, size: 60, rgb: red},
	}, Options{Regulars: []string{"green", "red"}})
	if got := species(sink); len(got) != 2 || got[0] != "green" || got[1] != "red" {
		t.Fatalf("named %q, want [green red]", got)
	}
	if s := cam.Status(); s.Held != 0 {
		t.Errorf("held %d, want 0", s.Held)
	}
}

func TestABirdNeverRecordedHereWaitsForAYes(t *testing.T) {
	// Red is never recorded here. A long clear sighting of it is not named, and
	// neither is one at a camera where red was named before. Blue is named.
	outside := func(id string) bool { return id == "red" }
	sink, _, cam := play(t, 600, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red},
		{from: 300, to: 349, x: 50, y: 100, size: 60, rgb: blue},
	}, Options{Outside: outside, OutsideNote: "never recorded in XX", Regulars: []string{"red"}})
	if got := species(sink); len(got) != 2 || got[0] != "" || got[1] != "blue" {
		t.Fatalf("named %q, want [\"\" blue]", got)
	}
	for _, tr := range sink.tracks {
		switch {
		case tr.Species == "" && (len(tr.Candidates) == 0 || tr.Candidates[0].ID != "red" || sink.notes[tr.ID] != "never recorded in XX"):
			t.Errorf("the waiting sighting: guesses %+v, note %q", tr.Candidates, sink.notes[tr.ID])
		case tr.Species == "blue" && sink.notes[tr.ID] != "":
			t.Errorf("the named sighting has the note %q", sink.notes[tr.ID])
		}
	}
	// The waiting sighting is still a visit (an unknown bird), not dropped.
	if len(sink.visits) != 2 {
		t.Errorf("%d visits, want 2 (the waiting bird and the blue one)", len(sink.visits))
	}
	s := cam.Status()
	if s.Outside != 1 || s.Named != 1 || s.Held != 0 {
		t.Errorf("figures say %d waiting, %d named, %d held back; want 1, 1 and 0", s.Outside, s.Named, s.Held)
	}
	if want := "1 waiting for a yes (never recorded in XX)"; !strings.Contains(s.Line, want) {
		t.Errorf("the status line %q does not say %q", s.Line, want)
	}
	// Without the rule red is named as before.
	plain, _, _ := play(t, 100, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red}}, Options{})
	if got := species(plain); len(got) != 1 || got[0] != "red" {
		t.Errorf("with no rule red was named %q", got)
	}
}

func TestASpeciesWithoutAYesNeedsAClearGuessEveryTime(t *testing.T) {
	// Green (guessed at 0.6) cleared the first-sighting bar on an earlier day,
	// so it is a regular, but the owner has not said yes to it: each of its
	// sightings stays unnamed. Red (0.95) has no yes either and is named.
	// Blue (0.9) is confirmed.
	confirmed := func(id string) bool { return id == "blue" }
	sink, _, cam := play(t, 600, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green},
		{from: 200, to: 249, x: 50, y: 100, size: 60, rgb: red},
		{from: 400, to: 449, x: 50, y: 100, size: 60, rgb: blue},
	}, Options{Regulars: []string{"green"}, Confirmed: confirmed})
	if got := species(sink); len(got) != 3 || got[0] != "" || got[1] != "red" || got[2] != "blue" {
		t.Fatalf("named %q, want [\"\" red blue]", got)
	}
	if s := cam.Status(); s.Held != 1 {
		t.Errorf("held %d, want 1", s.Held)
	}
	// Once the owner says yes to green, it is named from NameMin again.
	sink, _, _ = play(t, 100, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green}},
		Options{Regulars: []string{"green"}, Confirmed: func(id string) bool { return id == "green" }})
	if got := species(sink); len(got) != 1 || got[0] != "green" {
		t.Errorf("confirmed green was named %q", got)
	}
	// Turned off, or with no Confirmed (a replay), the old rules apply.
	for _, o := range []Options{{Regulars: []string{"green"}, Confirmed: confirmed, UnconfirmedMin: -1}, {Regulars: []string{"green"}}} {
		sink, _, _ = play(t, 100, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green}}, o)
		if got := species(sink); len(got) != 1 || got[0] != "green" {
			t.Errorf("with %+v green was named %q", o.UnconfirmedMin, got)
		}
	}
}

func TestTheFirstSightingRuleCanBeTurnedOff(t *testing.T) {
	sink, _, _ := play(t, 300, []bird{
		{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: green},
		{from: 100, to: 103, x: 300, y: 100, size: 60, rgb: red},
	}, Options{FirstMin: -1})
	if got := species(sink); len(got) != 2 || got[0] != "green" || got[1] != "red" {
		t.Fatalf("named %q, want [green red]", got)
	}
}

// paintBetter stands in for the large stream: it counts the frames it is
// shown and swaps every picture but the last of a finished bird for a blue one.
type paintBetter struct {
	mu      sync.Mutex
	watched int
	asked   []int64
}

func (p *paintBetter) Watch(f *core.Frame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(f.RGB) == f.W*f.H*3 { // the frame has not been released yet
		p.watched++
	}
}

func (p *paintBetter) Improve(_ context.Context, tr *core.Track) int {
	p.mu.Lock()
	p.asked = append(p.asked, tr.ID)
	p.mu.Unlock()
	n := 0
	for i := range tr.Shots {
		if i > 0 && i == len(tr.Shots)-1 {
			break
		}
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for j := 0; j < len(img.Pix); j += 4 {
			img.Pix[j+2], img.Pix[j+3] = 255, 255
		}
		tr.Shots[i].Crop, tr.Shots[i].FrameW, tr.Shots[i].FrameH = img, 3840, 2160
		n++
	}
	return n
}

func TestABirdIsNamedFromItsBetterPictures(t *testing.T) {
	// A red bird on the watched stream; the better pictures of it are blue.
	better := &paintBetter{}
	sink, _, cam := play(t, 120, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red}}, Options{Better: better})
	if better.watched != 120 {
		t.Errorf("the better stream was shown %d frames, want all 120", better.watched)
	}
	if len(sink.tracks) != 1 || len(better.asked) != 1 || better.asked[0] != sink.tracks[0].ID {
		t.Fatalf("%d sightings saved, better pictures asked for %v", len(sink.tracks), better.asked)
	}
	tr := sink.tracks[0]
	if tr.Species != "blue" {
		t.Errorf("the bird was named %q: it must be named from its better pictures (blue)", tr.Species)
	}
	if len(tr.Shots) < 2 || tr.Shots[0].FrameW != 3840 {
		t.Fatalf("the saved sighting has %d pictures, the first from a frame %d wide", len(tr.Shots), tr.Shots[0].FrameW)
	}
	s := cam.Status()
	if s.BetterShots != int64(len(tr.Shots)-1) || s.PlainShots != 1 {
		t.Errorf("figures say %d better and %d plain pictures, want %d and 1", s.BetterShots, s.PlainShots, len(tr.Shots)-1)
	}
	if want := "pictures from the large stream"; !strings.Contains(s.Line, want) {
		t.Errorf("the status line %q does not mention %q", s.Line, want)
	}
	_, _, plain := play(t, 20, nil, Options{})
	if strings.Contains(plain.Status().Line, "large stream") {
		t.Errorf("with no better stream the status line must not mention one: %q", plain.Status().Line)
	}
}

// lookBetter stands in for the large stream's second look: it gives every
// picture the answer `say` returns for its place in the sighting, and paints
// the pictures that show a bird blue.
type lookBetter struct {
	say func(i int) core.Second
}

func (lookBetter) Watch(*core.Frame) {}

func (l lookBetter) Improve(_ context.Context, tr *core.Track) int {
	for i := range tr.Shots {
		tr.Shots[i].Second = l.say(i)
		if tr.Shots[i].Second == core.SecondBird {
			img := image.NewRGBA(image.Rect(0, 0, 64, 64))
			for j := 0; j < len(img.Pix); j += 4 {
				img.Pix[j+2], img.Pix[j+3] = 255, 255
			}
			tr.Shots[i].Crop = img
		}
	}
	return len(tr.Shots)
}

func TestASightingWithNoBirdInTheLargePicturesIsDropped(t *testing.T) {
	// The small stream follows something red for ten seconds; the large
	// stream shows no bird in any of its pictures.
	better := lookBetter{say: func(int) core.Second { return core.SecondNoBird }}
	sink, _, cam := play(t, 120, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red}}, Options{Better: better})
	if len(sink.tracks) != 1 {
		t.Fatalf("%d sightings saved, want 1", len(sink.tracks))
	}
	tr := sink.tracks[0]
	if tr.Species != "" || len(tr.Candidates) != 0 {
		t.Errorf("the sighting was named %q with %d guesses: it must not be named at all", tr.Species, len(tr.Candidates))
	}
	if got := sink.notes[tr.ID]; got != NoBirdNote {
		t.Errorf("note %q, want %q", got, NoBirdNote)
	}
	if len(sink.visits) != 0 {
		t.Errorf("%d visits: a sighting without a bird is not a visit", len(sink.visits))
	}
	s := cam.Status()
	if s.NoBird != 1 || s.Named != 0 {
		t.Errorf("figures say %d without a bird and %d named, want 1 and 0", s.NoBird, s.Named)
	}
	if want := "1 without a bird there"; !strings.Contains(s.Line, want) {
		t.Errorf("the status line %q does not say %q", s.Line, want)
	}
}

func TestOnlyThePicturesThatShowABirdAreNamed(t *testing.T) {
	// The first picture shows no bird in the large stream (it stays red), the
	// others do (blue). The name must come from the others.
	better := lookBetter{say: func(i int) core.Second {
		if i == 0 {
			return core.SecondNoBird
		}
		return core.SecondBird
	}}
	sink, _, cam := play(t, 120, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red}}, Options{Better: better})
	if len(sink.tracks) != 1 || len(sink.tracks[0].Shots) < 2 {
		t.Fatalf("%d sightings saved; the test needs one with two pictures or more", len(sink.tracks))
	}
	if got := sink.tracks[0].Species; got != "blue" {
		t.Errorf("named %q: the picture without a bird must be left out of naming (want blue)", got)
	}
	if s := cam.Status(); s.NoBird != 0 {
		t.Errorf("figures say %d sightings without a bird, want 0", s.NoBird)
	}
}

func TestASightingNotLookedAtAgainIsNamedAsBefore(t *testing.T) {
	// One picture could not be looked at again (no answer): the sighting is
	// not dropped, whatever the others said.
	better := lookBetter{say: func(i int) core.Second {
		if i == 0 {
			return core.SecondNone
		}
		return core.SecondNoBird
	}}
	sink, _, _ := play(t, 120, []bird{{from: 0, to: 49, x: 50, y: 100, size: 60, rgb: red}}, Options{Better: better})
	if len(sink.tracks) != 1 || sink.tracks[0].Species != "red" {
		t.Fatalf("sightings %d, named %q: want one, named red", len(sink.tracks), sink.tracks[0].Species)
	}
}

func TestThePicturesAreRankedAgainAfterTheSecondLook(t *testing.T) {
	// As the picker left them: best mark first. The second look found no bird in
	// the first, the bird only weakly in the second, clearly in the third, and
	// did not look at the fourth.
	shots := []core.Shot{
		{Quality: 0.9, Score: 0.1, Second: core.SecondNoBird},
		{Quality: 0.8, Score: 0.26, Second: core.SecondBird},
		{Quality: 0.5, Score: 0.81, Second: core.SecondBird},
		{Quality: 0.3, Score: 0.6, Second: core.SecondNone},
	}
	settle(shots)
	want := []float64{0.81, 0.6, 0.26, 0.1} // by score, to tell them apart
	for i, s := range shots {
		if s.Score != want[i] {
			t.Fatalf("picture %d has the score %.2f, want the order %v", i, s.Score, want)
		}
	}
	if d := shots[2].Quality - 0.08; shots[0].Quality != 0.5 || shots[1].Quality != 0.3 || d > 1e-9 || d < -1e-9 || shots[3].Quality != 0 {
		t.Errorf("marks %v %v %v %v, want 0.5 0.3 0.08 0", shots[0].Quality, shots[1].Quality, shots[2].Quality, shots[3].Quality)
	}
}

// restless plays n frames of a picture that never stops moving (a bright
// square that jumps about, as flickering lights do) with the motion check in
// force, and returns how often the finder ran in each second.
func restless(t *testing.T, n int, birds []bird, o Options) (*memSink, []int) {
	t.Helper()
	start := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	frames := make(chan *core.Frame)
	go func() {
		defer close(frames)
		for i := 0; i < n; i++ {
			f := &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / fps),
				W: fw, H: fh, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3), Scale: 1}
			for p := range f.Det {
				f.Det[p] = 40
			}
			// A 24 px square somewhere new on every frame.
			x0, y0 := 40+(i*97)%400, 60+(i*53)%300
			for y := y0; y < y0+24; y++ {
				for x := x0; x < x0+24; x++ {
					p := (y*core.DetSize + x) * 3
					f.Det[p], f.Det[p+1], f.Det[p+2] = 230, 230, 230
				}
			}
			binary.LittleEndian.PutUint32(f.Det, uint32(i))
			frames <- f
		}
	}()
	o.Camera = "cam"
	sink := newSink()
	finder := &countFinder{scriptFinder: scriptFinder{birds: birds}, perSecond: make([]int, n/fps+1)}
	cam := New(o, finder, colourNamer{}, sink, nil)
	if err := cam.Run(context.Background(), frames); err != nil {
		t.Fatal(err)
	}
	return sink, finder.perSecond
}

// countFinder is a scriptFinder that notes in which second each run was.
type countFinder struct {
	scriptFinder
	perSecond []int
}

func (c *countFinder) Find(ctx context.Context, det []byte, scale float64) ([]core.Detection, error) {
	c.perSecond[int(binary.LittleEndian.Uint32(det))/fps]++
	return c.scriptFinder.Find(ctx, det, scale)
}

func TestTheFinderRestsWhenAMovingPictureHasHeldNothingForAWhile(t *testing.T) {
	// 80 s of a restless picture; a bird is there from second 50 to 56.
	b := bird{from: 50 * fps, to: 56 * fps, x: 100, y: 100, size: 60, rgb: red}
	sink, runs := restless(t, 80*fps, []bird{b}, Options{})
	for s := 2; s < 19; s++ {
		if runs[s] != fps {
			t.Fatalf("second %d, before the rest: the finder ran %d times, want every frame (%d)", s, runs[s], fps)
		}
	}
	for s := 22; s < 49; s++ {
		if runs[s] < 1 || runs[s] > 2 {
			t.Fatalf("second %d, resting: the finder ran %d times, want once a second", s, runs[s])
		}
	}
	// The bird is found within a second and then watched on every frame.
	for s := 51; s <= 55; s++ {
		if runs[s] != fps {
			t.Fatalf("second %d, with a bird: the finder ran %d times, want every frame", s, runs[s])
		}
	}
	if len(sink.tracks) != 1 {
		t.Fatalf("%d sightings, want the one bird", len(sink.tracks))
	}
	if d := sink.tracks[0].End.Sub(sink.tracks[0].Start); d < 4*time.Second {
		t.Errorf("the sighting lasted %v, want most of the bird's 6 s", d)
	}
	// And it rests again 20 s after the bird left.
	if runs[79] > 2 {
		t.Errorf("second 79: the finder ran %d times, want it resting again", runs[79])
	}
}

func TestBoxesTooSmallToKeepDoNotKeepTheFinderAwake(t *testing.T) {
	// At night the finder may return a speck on every run (a light, a leaf).
	// The speck is under MinSide and thrown away, so it must not count as a
	// bird found: the finder still rests after QuietAfter.
	speck := bird{from: 0, to: 80 * fps, x: 300, y: 200, size: 8, rgb: red, still: true}
	sink, runs := restless(t, 80*fps, []bird{speck}, Options{})
	for s := 25; s < 79; s++ {
		if runs[s] > 2 {
			t.Fatalf("second %d: the finder ran %d times, want it resting (a speck is not a bird)", s, runs[s])
		}
	}
	if len(sink.tracks) != 0 {
		t.Errorf("%d sightings from a speck, want none", len(sink.tracks))
	}
}

func TestTheRestCanBeTurnedOff(t *testing.T) {
	_, runs := restless(t, 40*fps, nil, Options{QuietAfter: -1})
	if runs[35] != fps {
		t.Errorf("second 35: the finder ran %d times, want every frame", runs[35])
	}
}
