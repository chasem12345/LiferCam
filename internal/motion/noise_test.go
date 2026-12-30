package motion

import (
	"math/rand"
	"testing"
)

// flicker paints a patch whose brightness jumps at random on every frame,
// like lights twinkling through leaves.
func flicker(b []byte, rng *rand.Rand) {
	for y := 40; y < 64; y += 4 {
		for x := 40; x < 64; x += 4 {
			square(b, x, y, 4, byte(40+rng.Intn(180)))
		}
	}
}

// movingShare runs frames pictures through d and returns the share of them
// that reported motion.
func movingShare(d *Detector, s scene, frames int, paint func(b []byte, i int)) float64 {
	moving := 0
	for i := 0; i < frames; i++ {
		b := s.picture(0)
		paint(b, i)
		if d.Update(b, s.scale, s.fw, s.fh).Moving {
			moving++
		}
	}
	return float64(moving) / float64(frames)
}

func TestFlickeringPlaceStopsCounting(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	rng := rand.New(rand.NewSource(7))
	paint := func(b []byte, _ int) { flicker(b, rng) }

	// Without the noise level, the patch fires for ever.
	off := New(Options{NoiseK: -1})
	warm(t, off, s)
	movingShare(off, s, 600, paint)
	if got := movingShare(off, s, 200, paint); got < 0.9 {
		t.Fatalf("with the noise level off the flicker should keep firing, fired on %.0f%%", 100*got)
	}

	d := New(Options{})
	warm(t, d, s)
	movingShare(d, s, 600, paint) // two minutes at five frames a second
	if got := movingShare(d, s, 200, paint); got > 0.05 {
		t.Fatalf("the flicker still fires on %.0f%% of frames after two minutes", 100*got)
	}

	// A mover somewhere else is still seen at once, and only there.
	b := s.picture(0)
	flicker(b, rng)
	square(b, 300, 200, 24, 230)
	r := d.Update(b, s.scale, s.fw, s.fh)
	if !r.Moving || len(r.Regions) != 1 {
		t.Fatalf("a mover beside a flickering place: %+v", r)
	}
	c := r.Regions[0]
	if x, y := 300/s.scale, 200/s.scale; c[0] > x || c[2] < x || c[1] > y || c[3] < y {
		t.Fatalf("the region %v is not at the mover", c)
	}
	if r.Raised <= 0 || r.Raised > 0.01 {
		t.Fatalf("only the flickering patch should be held to a higher bar, share %.4f", r.Raised)
	}
}

func TestVisitorIsNotHeldToAHigherBar(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	d := New(Options{})
	warm(t, d, s)
	// Something sits at the same place for two seconds out of every ten,
	// for five minutes: every arrival must still be seen.
	for round := 0; round < 30; round++ {
		for i := 0; i < 50; i++ {
			b := s.picture(0)
			if i < 10 {
				square(b, 200, 100, 24, 200)
			}
			r := d.Update(b, s.scale, s.fw, s.fh)
			if i == 0 && !r.Moving {
				t.Fatalf("round %d: the arrival was not seen: %+v", round, r)
			}
			if r.Raised != 0 {
				t.Fatalf("round %d frame %d: a place visited now and then is held to a higher bar (%.4f)", round, i, r.Raised)
			}
		}
	}
}
