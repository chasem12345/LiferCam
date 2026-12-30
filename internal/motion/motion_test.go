package motion

import (
	"math"
	"math/rand"
	"testing"

	"lifercam/internal/core"
)

// scene builds finder pictures for a frame of fw x fh at the given scale.
type scene struct {
	fw, fh int
	scale  float64
	vw, vh int
}

func newScene(fw, fh int, scale float64) scene {
	return scene{fw, fh, scale, int(math.Round(float64(fw) * scale)), int(math.Round(float64(fh) * scale))}
}

// picture returns a finder picture: a gentle gradient background with the
// given brightness offset, grey padding outside the frame.
func (s scene) picture(offset int) []byte {
	b := make([]byte, core.DetSize*core.DetSize*3)
	for i := range b {
		b[i] = core.DetPad
	}
	for y := 0; y < s.vh; y++ {
		for x := 0; x < s.vw; x++ {
			v := byte(60 + (x+y)/16 + offset)
			o := (y*core.DetSize + x) * 3
			b[o], b[o+1], b[o+2] = v, v, v
		}
	}
	return b
}

// square paints a bright square of side px finder pixels at finder x, y.
func square(b []byte, x, y, side int, v byte) {
	for yy := y; yy < y+side; yy++ {
		for xx := x; xx < x+side; xx++ {
			if xx < 0 || yy < 0 || xx >= core.DetSize || yy >= core.DetSize {
				continue
			}
			o := (yy*core.DetSize + xx) * 3
			b[o], b[o+1], b[o+2] = v, v, v
		}
	}
}

func warm(t *testing.T, d *Detector, s scene) {
	t.Helper()
	for i := 0; i < 8; i++ {
		r := d.Update(s.picture(0), s.scale, s.fw, s.fh)
		if !r.Warmup || r.Moving {
			t.Fatalf("frame %d: expected warm-up without motion, got %+v", i, r)
		}
	}
}

func TestStillSceneNoMotion(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	d := New(Options{})
	warm(t, d, s)
	for i := 0; i < 60; i++ {
		r := d.Update(s.picture(0), s.scale, s.fw, s.fh)
		if r.Moving || r.Warmup || r.Global || len(r.Regions) != 0 {
			t.Fatalf("frame %d: still scene reported %+v", i, r)
		}
	}
}

func TestNoiseBelowThresholdNoMotion(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	d := New(Options{})
	rng := rand.New(rand.NewSource(1))
	noisy := func() []byte {
		p := s.picture(0)
		for y := 0; y < s.vh; y++ {
			for x := 0; x < s.vw; x++ {
				o := (y*core.DetSize + x) * 3
				n := rng.Intn(21) - 10 // +-10 per pixel, before cell averaging
				for c := 0; c < 3; c++ {
					p[o+c] = byte(int(p[o+c]) + n)
				}
			}
		}
		return p
	}
	for i := 0; i < 8; i++ {
		d.Update(noisy(), s.scale, s.fw, s.fh)
	}
	for i := 0; i < 80; i++ {
		r := d.Update(noisy(), s.scale, s.fw, s.fh)
		if r.Moving {
			t.Fatalf("frame %d: noise reported as motion: %+v", i, r)
		}
	}
}

func TestSingleCellNoiseIgnored(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	d := New(Options{})
	warm(t, d, s)
	p := s.picture(0)
	square(p, 100, 100, 4, 250) // exactly one cell
	r := d.Update(p, s.scale, s.fw, s.fh)
	if r.Moving || len(r.Regions) != 0 {
		t.Fatalf("one changed cell must be ignored, got %+v", r)
	}
	if r.Fraction <= 0 {
		t.Fatalf("Fraction should still count the cell, got %v", r.Fraction)
	}
}

// A mover crossing a non-square frame gives one region that follows it and
// lands on the right place in full-frame pixels.
func TestMovingSquareFollowed(t *testing.T) {
	s := newScene(1600, 800, 0.4) // 640 x 320 covered, padding below
	d := New(Options{})
	warm(t, d, s)
	const side = 40
	pad := 16.0
	for i := 0; i < 40; i++ {
		x, y := 20+i*12, 100+i*3
		p := s.picture(0)
		square(p, x, y, side, 230)
		r := d.Update(p, s.scale, s.fw, s.fh)
		if !r.Moving || len(r.Regions) != 1 {
			t.Fatalf("step %d: want one region, got %+v", i, r)
		}
		b := r.Regions[0]
		want := core.Box{float64(x) / s.scale, float64(y) / s.scale, float64(x+side) / s.scale, float64(y+side) / s.scale}
		// The box holds the square, with at most the padding and a cell of slack.
		slack := pad + 2*4/s.scale
		if b[0] > want[0] || b[1] > want[1] || b[2] < want[2] || b[3] < want[3] {
			t.Fatalf("step %d: box %v does not hold the square %v", i, b, want)
		}
		if want[0]-b[0] > slack || want[1]-b[1] > slack || b[2]-want[2] > slack || b[3]-want[3] > slack {
			t.Fatalf("step %d: box %v is too loose around %v (slack %.0f)", i, b, want, slack)
		}
		if b[2] > float64(s.fw) || b[3] > float64(s.fh) || b[0] < 0 || b[1] < 0 {
			t.Fatalf("step %d: box %v leaves the frame", i, b)
		}
	}
}

func TestGlobalChangeSettles(t *testing.T) {
	s := newScene(1280, 720, 0.5)
	d := New(Options{})
	warm(t, d, s)
	for i := 0; i < 5; i++ {
		if r := d.Update(s.picture(0), s.scale, s.fw, s.fh); r.Moving {
			t.Fatal("moving before the step")
		}
	}
	r := d.Update(s.picture(60), s.scale, s.fw, s.fh)
	if !r.Global || !r.Moving || len(r.Regions) != 0 {
		t.Fatalf("brightness step: want Global+Moving and no regions, got %+v", r)
	}
	for i := 0; i < 6; i++ {
		r = d.Update(s.picture(60), s.scale, s.fw, s.fh)
		if r.Moving || r.Global || len(r.Regions) != 0 {
			t.Fatalf("frame %d after the step still reports %+v", i, r)
		}
	}
	// And a mover is seen again afterwards.
	p := s.picture(60)
	square(p, 200, 150, 40, 250)
	if r = d.Update(p, s.scale, s.fw, s.fh); len(r.Regions) != 1 {
		t.Fatalf("mover after the settle: %+v", r)
	}
}

func TestGlobalRampMovingOnce(t *testing.T) {
	s := newScene(1280, 720, 0.5)
	d := New(Options{})
	warm(t, d, s)
	moving := 0
	for _, off := range []int{50, 100, 150, 150, 150, 150, 150, 150, 150} {
		r := d.Update(s.picture(off), s.scale, s.fw, s.fh)
		if r.Moving {
			moving++
		}
		if r.Moving && len(r.Regions) != 0 {
			t.Fatal("regions during a global change")
		}
	}
	if moving != 1 {
		t.Fatalf("a ramp of global changes should say Moving once, said %d times", moving)
	}
}

func TestArrivingObjectStopsCounting(t *testing.T) {
	s := newScene(1280, 720, 0.5)
	d := New(Options{})
	warm(t, d, s)
	moving := 0
	last := -1
	for i := 0; i < 120; i++ {
		p := s.picture(0)
		square(p, 300, 150, 50, 240) // arrives at frame 0 and stays
		r := d.Update(p, s.scale, s.fw, s.fh)
		if r.Moving {
			moving++
			last = i
		}
	}
	if moving == 0 {
		t.Fatal("an arriving object should count at first")
	}
	// Catch-up begins after 25 frames; the background then takes a few more.
	if last > 25+25 {
		t.Fatalf("object kept counting until frame %d", last)
	}
}

func TestTwoMoversTwoRegions(t *testing.T) {
	s := newScene(1280, 720, 0.5)
	d := New(Options{})
	warm(t, d, s)
	p := s.picture(0)
	square(p, 60, 60, 40, 240)
	square(p, 500, 250, 40, 20)
	r := d.Update(p, s.scale, s.fw, s.fh)
	if len(r.Regions) != 2 {
		t.Fatalf("want two regions, got %+v", r)
	}
}

func TestCloseMoversMerge(t *testing.T) {
	s := newScene(1280, 720, 0.5)
	d := New(Options{})
	warm(t, d, s)
	p := s.picture(0)
	square(p, 100, 100, 24, 240)
	square(p, 132, 100, 24, 240) // 8 pixels (2 cells) apart
	r := d.Update(p, s.scale, s.fw, s.fh)
	if len(r.Regions) != 1 {
		t.Fatalf("close movers should merge, got %+v", r)
	}
}

func TestPaddingNeverMoves(t *testing.T) {
	s := newScene(1600, 800, 0.4)
	d := New(Options{})
	warm(t, d, s)
	rng := rand.New(rand.NewSource(2))
	for i := 0; i < 30; i++ {
		p := s.picture(0)
		// Wild flicker in the padding: it is not part of the camera frame.
		for y := s.vh; y < core.DetSize; y++ {
			for x := 0; x < core.DetSize; x++ {
				v := byte(rng.Intn(256))
				o := (y*core.DetSize + x) * 3
				p[o], p[o+1], p[o+2] = v, v, v
			}
		}
		r := d.Update(p, s.scale, s.fw, s.fh)
		if r.Moving || r.Fraction != 0 {
			t.Fatalf("frame %d: padding gave %+v", i, r)
		}
	}
}

func TestSizeChangeStartsOver(t *testing.T) {
	a := newScene(1280, 720, 0.5)
	b := newScene(1000, 562, 0.64)
	d := New(Options{})
	warm(t, d, a)
	if r := d.Update(b.picture(0), b.scale, b.fw, b.fh); !r.Warmup {
		t.Fatalf("a new frame size should start warm-up, got %+v", r)
	}
}

func BenchmarkUpdate(b *testing.B) {
	s := newScene(1920, 1080, 640.0/1920)
	d := New(Options{})
	pics := make([][]byte, 8)
	for i := range pics {
		pics[i] = s.picture(0)
		square(pics[i], 100+i*20, 150, 40, 240)
	}
	for i := 0; i < 8; i++ {
		d.Update(s.picture(0), s.scale, s.fw, s.fh)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Update(pics[i%len(pics)], s.scale, s.fw, s.fh)
	}
}
