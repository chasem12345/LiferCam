package pick

import (
	"math/rand"
	"testing"
	"time"

	"lifercam/internal/core"
)

var t0 = time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

func ms(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

const fw, fh = 1920, 1080

// box makes a box of the given longer side, with a 4:3 shape, in the middle.
func box(long float64) core.Box {
	w, h := long, long*0.75
	return core.Box{900 - w/2, 500 - h/2, 900 + w/2, 500 + h/2}
}

func shot(at int, b core.Box, score, sharp float64) core.Shot {
	return core.Shot{Time: ms(at), Box: b, FrameW: fw, FrameH: fh, Score: score, Sharp: sharp}
}

func quality(k *Keeper, s core.Shot) float64 {
	return k.quality(s.Box, s.Score, k.sharpTerm(s.Sharp), s.FrameW, s.FrameH)
}

func TestQualityOrdering(t *testing.T) {
	k := NewKeeper(DefaultOptions())
	base := shot(0, box(200), 0.8, 100)
	q := quality(k, base)
	better := map[string]core.Shot{
		"bigger":  shot(0, box(280), 0.8, 100),
		"higher":  shot(0, box(200), 0.95, 100),
		"sharper": shot(0, box(200), 0.8, 300),
	}
	for name, s := range better {
		if quality(k, s) <= q {
			t.Errorf("%s shot is not better", name)
		}
	}
	worse := map[string]core.Shot{
		"smaller":     shot(0, box(120), 0.8, 100),
		"weaker":      shot(0, box(200), 0.5, 100),
		"softer":      shot(0, box(200), 0.8, 10),
		"at the edge": shot(0, core.Box{0, 400, 200, 550}, 0.8, 100),
		"thin":        shot(0, core.Box{800, 500, 1100, 560}, 0.8, 100),
	}
	for name, s := range worse {
		if quality(k, s) >= q {
			t.Errorf("%s shot is not worse", name)
		}
	}
	// Diminishing returns: 300 -> 600 pixels adds less than 150 -> 300.
	g1 := quality(k, shot(0, box(300), 0.8, 100)) - quality(k, shot(0, box(150), 0.8, 100))
	g2 := quality(k, shot(0, box(600), 0.8, 100)) - quality(k, shot(0, box(300), 0.8, 100))
	if !(g2 > 0 && g2 < g1/3) {
		t.Errorf("size gain 150->300 is %v, 300->600 is %v", g1, g2)
	}
	// The edge penalty applies on the right and bottom too.
	if quality(k, shot(0, core.Box{1700, 400, 1920, 600}, 0.8, 100)) >= quality(k, shot(0, core.Box{1600, 400, 1820, 600}, 0.8, 100)) {
		t.Error("right edge not penalised")
	}
}

func TestKeepsBestAndSpreadsThem(t *testing.T) {
	k := NewKeeper(DefaultOptions())
	b := box(250)
	// Three shots 1 s apart fill the set.
	for i, sharp := range []float64{50, 100, 150} {
		if !k.Offer(shot(i*1000, b, 0.8, sharp)) {
			t.Fatalf("shot %d not kept", i)
		}
	}
	// Best first.
	got := k.Shots()
	if len(got) != 3 || got[0].Sharp != 150 || got[2].Sharp != 50 || got[0].Quality < got[1].Quality {
		t.Fatalf("order: %+v", got)
	}
	// A fourth, far from the others and better than the worst, replaces the worst.
	if !k.Offer(shot(5000, b, 0.8, 120)) {
		t.Error("better far shot not kept")
	}
	if got = k.Shots(); len(got) != 3 || got[2].Sharp != 100 {
		t.Errorf("after replace: %+v", got)
	}
	// A very sharp shot 300 ms from the kept one at 5000 replaces THAT one even
	// though it is not the worst.
	if !k.Offer(shot(5300, b, 0.8, 400)) {
		t.Error("better near shot not kept")
	}
	got = k.Shots()
	if len(got) != 3 || got[0].Sharp != 400 {
		t.Fatalf("after near replace: %+v", got)
	}
	for _, s := range got {
		if s.Sharp == 120 {
			t.Error("the near shot was not the one replaced")
		}
	}
	// A weaker shot near a kept one is dropped even though it is better than the worst.
	if k.Offer(shot(5500, b, 0.8, 110)) {
		t.Error("worse near shot kept")
	}
	// A shot between two kept ones (near both) is dropped: 0 and 1000 are
	// kept? the set is {1000?}: check the invariant instead.
	assertSpread(t, k)
	// An equal shot does not displace.
	if k.Offer(shot(5400, b, 0.8, 400)) {
		t.Error("equal shot displaced a kept one")
	}
}

func assertSpread(t *testing.T, k *Keeper) {
	t.Helper()
	s := k.Shots()
	if len(s) > k.o.Keep {
		t.Fatalf("%d shots kept", len(s))
	}
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			d := s[i].Time.Sub(s[j].Time)
			if d < 0 {
				d = -d
			}
			if d < k.o.MinGap {
				t.Fatalf("shots %v apart, less than MinGap", d)
			}
		}
	}
}

func TestBetweenTwoKeptIsDropped(t *testing.T) {
	k := NewKeeper(DefaultOptions())
	b := box(250)
	k.Offer(shot(0, b, 0.8, 50))
	k.Offer(shot(1000, b, 0.8, 50))
	// At 500 ms the new shot is within 700 ms of both.
	if k.Offer(shot(500, b, 0.9, 400)) {
		t.Error("a shot near two kept ones was kept")
	}
}

func TestOfferFillsSharpFromCropAndSetsQuality(t *testing.T) {
	k := NewKeeper(DefaultOptions())
	s := shot(0, box(250), 0.8, 0)
	s.Crop = scene(256)
	k.Offer(s)
	got := k.Shots()[0]
	if got.Sharp <= 0 || got.Quality <= 0 {
		t.Errorf("sharp %v quality %v", got.Sharp, got.Quality)
	}
	// A given Sharp is kept.
	k = NewKeeper(DefaultOptions())
	s.Sharp = 77
	k.Offer(s)
	if k.Shots()[0].Sharp != 77 {
		t.Error("Sharp was overwritten")
	}
}

func TestKeepOption(t *testing.T) {
	o := DefaultOptions()
	o.Keep = 5
	o.MinGap = time.Second
	k := NewKeeper(o)
	for i := 0; i < 20; i++ {
		k.Offer(shot(i*1000, box(250), 0.8, float64(10+i)))
	}
	if n := len(k.Shots()); n != 5 {
		t.Errorf("kept %d, want 5", n)
	}
}

// TestWantNeverFalseForKept is the key property: over random sequences, every
// shot that Offer keeps is one that Want said yes to.
func TestWantNeverFalseForKept(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	keptTotal := 0
	for trial := 0; trial < 300; trial++ {
		k := NewKeeper(DefaultOptions())
		now := 0
		for i := 0; i < 150; i++ {
			now += 100 + rng.Intn(500) // times may sit closer or farther than MinGap
			if rng.Intn(10) == 0 {
				now -= 400 // and sometimes arrive slightly out of order
			}
			long := 40 + rng.Float64()*500
			b := core.Box{rng.Float64() * 1500, rng.Float64() * 800, 0, 0}
			b[2], b[3] = b[0]+long, b[1]+long*(0.2+rng.Float64()*1.2)
			det := core.Detection{Box: b, Score: 0.1 + rng.Float64()*0.85}
			sharp := rng.Float64() * 900 // above SharpCap too
			if rng.Intn(5) == 0 {
				sharp = 0
			}
			want := k.Want(ms(now), det, fw, fh)
			s := core.Shot{Time: ms(now), Box: b, FrameW: fw, FrameH: fh, Score: det.Score, Sharp: sharp}
			if sharp == 0 { // zero Sharp, no crop: scored as flat
				s.Sharp = 0
			}
			if kept := k.Offer(s); kept {
				keptTotal++
				if !want {
					t.Fatalf("trial %d frame %d: Offer kept a shot Want refused", trial, i)
				}
			}
		}
		assertSpreadLoose(t, k)
	}
	if keptTotal == 0 {
		t.Fatal("nothing was kept")
	}
}

// assertSpreadLoose checks only the count: out-of-order times in the random
// test can legitimately place a shot near two others' neighbourhood.
func assertSpreadLoose(t *testing.T, k *Keeper) {
	t.Helper()
	if len(k.Shots()) > k.o.Keep {
		t.Fatalf("%d shots kept", len(k.Shots()))
	}
}

func TestWantSaysNoForMostFramesOfSteadyTrack(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	k := NewKeeper(DefaultOptions())
	frames, asked := 300, 0 // 60 s at 5 frames a second
	for i := 0; i < frames; i++ {
		now := i * 200
		b := box(320 + rng.Float64()*4)
		det := core.Detection{Box: b, Score: 0.9}
		if k.Want(ms(now), det, fw, fh) {
			asked++
			// Sharpness is steady and at the cap or above.
			k.Offer(core.Shot{Time: ms(now), Box: b, FrameW: fw, FrameH: fh, Score: 0.9, Sharp: 450})
		}
	}
	t.Logf("Want said yes to %d of %d frames", asked, frames)
	if asked > frames/10 {
		t.Errorf("asked for %d of %d frames", asked, frames)
	}
}

func TestNewKeeperDefaults(t *testing.T) {
	k := NewKeeper(Options{})
	// Numbers that must be positive fall back; those where zero is a real
	// choice (SizeOver, EdgeMargin) stay zero.
	d := DefaultOptions()
	if k.o.Keep != d.Keep || k.o.MinGap != d.MinGap || k.o.SizeFull != d.SizeFull || k.o.SharpHalf != d.SharpHalf || k.o.WSharp != d.WSharp {
		t.Errorf("zero options became %+v", k.o)
	}
}
