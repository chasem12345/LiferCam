package pick

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"math/rand"
	"testing"

	"lifercam/internal/core"
)

// refRound and refSquareCropRect are the reference from the brief, with the
// rounding written out by hand so the test does not share code with SquareRect.
func refRound(x float64) float64 {
	f := math.Floor(x)
	switch frac := x - f; {
	case frac < 0.5:
		return f
	case frac > 0.5:
		return f + 1
	}
	if math.Mod(f, 2) == 0 {
		return f
	}
	return f + 1
}

func refSquareCropRect(box core.Box, width, height int) image.Rectangle {
	w, h := float64(width), float64(height)
	cx, cy := (box[0]+box[2])/2, (box[1]+box[3])/2
	side := math.Min(math.Max(box[2]-box[0], box[3]-box[1])*(1+2*0.125), math.Max(w, h))
	left := (w - side) / 2
	if side <= w {
		left = math.Min(math.Max(cx-side/2, 0), w-side)
	}
	top := (h - side) / 2
	if side <= h {
		top = math.Min(math.Max(cy-side/2, 0), h-side)
	}
	return image.Rect(int(refRound(left)), int(refRound(top)), int(refRound(left+side)), int(refRound(top+side)))
}

func TestSquareRect(t *testing.T) {
	cases := []struct {
		name string
		box  core.Box
		w, h int
		want image.Rectangle
	}{
		{"middle", core.Box{300, 200, 340, 240}, 640, 480, image.Rect(295, 195, 345, 245)},
		{"top left corner shifts in", core.Box{0, 0, 40, 40}, 640, 480, image.Rect(0, 0, 50, 50)},
		{"bottom right corner shifts in", core.Box{600, 440, 640, 480}, 640, 480, image.Rect(590, 430, 640, 480)},
		{"wide box", core.Box{100, 100, 300, 140}, 640, 480, image.Rect(75, 0, 325, 250)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SquareRect(c.box, c.w, c.h)
			if got != refSquareCropRect(c.box, c.w, c.h) {
				t.Errorf("differs from the reference: %v vs %v", got, refSquareCropRect(c.box, c.w, c.h))
			}
			if got != c.want {
				t.Errorf("got %v want %v", got, c.want)
			}
		})
	}
	// Bigger than the frame: side is capped at the frame's longer side and the
	// square is centred on the frame in the direction where it is too big.
	got := SquareRect(core.Box{-50, -50, 700, 530}, 640, 480)
	if got != refSquareCropRect(core.Box{-50, -50, 700, 530}, 640, 480) || got.Dx() != 640 || got.Min.X != 0 || got.Min.Y != -80 {
		t.Errorf("big box: %v", got)
	}
	if r := SquareRect(core.Box{math.NaN(), 0, 1, 1}, 100, 100); !r.Empty() {
		t.Errorf("NaN box gave %v", r)
	}
}

func TestSquareRectMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		w, h := 1+rng.Intn(2000), 1+rng.Intn(1500)
		// Coordinates in quarters, so exact .5 cases occur.
		q := func(max int) float64 { return float64(rng.Intn(max*4)) / 4 }
		x0, y0 := q(w)-20, q(h)-20
		box := core.Box{x0, y0, x0 + q(w), y0 + q(h)}
		if got, want := SquareRect(box, w, h), refSquareCropRect(box, w, h); got != want {
			t.Fatalf("box %v frame %dx%d: got %v want %v", box, w, h, got, want)
		}
	}
}

// testFrame has a recognisable value at every pixel.
func testFrame(w, h int) *core.Frame {
	f := &core.Frame{W: w, H: h, RGB: make([]byte, w*h*3)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * 3
			f.RGB[o], f.RGB[o+1], f.RGB[o+2] = byte(x%251+1), byte(y%251+1), byte((x+y)%251+1)
		}
	}
	return f
}

func checkPixels(t *testing.T, img *image.RGBA, f *core.Frame, r image.Rectangle) {
	t.Helper()
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			got := img.RGBAAt(x, y)
			sx, sy := r.Min.X+x, r.Min.Y+y
			want := [4]byte{0, 0, 0, 255}
			if sx >= 0 && sx < f.W && sy >= 0 && sy < f.H {
				o := (sy*f.W + sx) * 3
				want = [4]byte{f.RGB[o], f.RGB[o+1], f.RGB[o+2], 255}
			}
			if [4]byte{got.R, got.G, got.B, got.A} != want {
				t.Fatalf("pixel %d,%d = %v want %v", x, y, got, want)
			}
		}
	}
}

func TestCut(t *testing.T) {
	f := testFrame(640, 480)
	cases := []struct {
		name string
		box  core.Box
	}{
		{"middle", core.Box{300, 200, 340, 240}},
		{"top left corner", core.Box{0, 0, 30, 30}},
		{"top right corner", core.Box{610, 0, 640, 30}},
		{"bottom left corner", core.Box{0, 450, 30, 480}},
		{"bottom right corner", core.Box{610, 450, 640, 480}},
		{"bigger than the frame", core.Box{-50, -50, 700, 530}},
		{"wide and low", core.Box{0, 0, 640, 100}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img := Cut(f, c.box, 0)
			if img == nil {
				t.Fatal("nil")
			}
			r := SquareRect(c.box, f.W, f.H)
			if img.Bounds() != image.Rect(0, 0, r.Dx(), r.Dy()) {
				t.Fatalf("bounds %v for rect %v", img.Bounds(), r)
			}
			checkPixels(t, img, f, r)
		})
	}
	// The big box reaches outside the frame, so some of it is black.
	img := Cut(f, core.Box{-50, -50, 700, 530}, 0)
	if c := img.RGBAAt(10, 10); c.A != 255 || c.R != 0 || c.G != 0 || c.B != 0 {
		t.Errorf("outside part is %v, want opaque black", c)
	}
}

func TestCutShrinks(t *testing.T) {
	f := testFrame(1920, 1080)
	img := Cut(f, core.Box{500, 300, 1500, 900}, 768) // longer side 1000 -> square 1250
	if img.Bounds().Dx() != 768 || img.Bounds().Dy() != 768 {
		t.Errorf("size %v, want 768x768", img.Bounds())
	}
	if img.RGBAAt(400, 400).A != 255 {
		t.Error("alpha not opaque after shrinking")
	}
	// Exactly at the limit is not shrunk.
	img = Cut(f, core.Box{500, 300, 1100, 900}, 750) // 600 * 1.25 = 750
	if img.Bounds().Dx() != 750 {
		t.Errorf("size %v, want 750", img.Bounds())
	}
	// A flat colour stays that colour through the filter.
	flat := &core.Frame{W: 1000, H: 1000, RGB: make([]byte, 3000000)}
	for i := range flat.RGB {
		flat.RGB[i] = 90
	}
	c := Cut(flat, core.Box{100, 100, 900, 900}, 200).RGBAAt(100, 100)
	if c.R < 89 || c.R > 91 || c.A != 255 {
		t.Errorf("flat colour became %v", c)
	}
}

func TestCutOwnsItsPixels(t *testing.T) {
	f := testFrame(320, 240)
	img := Cut(f, core.Box{100, 80, 160, 140}, 0)
	want := append([]byte(nil), img.Pix...)
	for i := range f.RGB {
		f.RGB[i] = 7
	}
	for i := range want {
		if img.Pix[i] != want[i] {
			t.Fatal("the cut picture changed when the frame buffer was overwritten")
		}
	}
	f = testFrame(1920, 1080)
	small := Cut(f, core.Box{500, 300, 1500, 900}, 300)
	want = append([]byte(nil), small.Pix...)
	for i := range f.RGB {
		f.RGB[i] = 7
	}
	for i := range want {
		if small.Pix[i] != want[i] {
			t.Fatal("the shrunk picture changed")
		}
	}
}

func TestCutBadInput(t *testing.T) {
	if Cut(nil, core.Box{0, 0, 10, 10}, 0) != nil {
		t.Error("nil frame")
	}
	if Cut(&core.Frame{W: 10, H: 10, RGB: make([]byte, 10)}, core.Box{0, 0, 5, 5}, 0) != nil {
		t.Error("short buffer")
	}
	if Cut(testFrame(10, 10), core.Box{math.NaN(), 0, 5, 5}, 0) != nil {
		t.Error("NaN box")
	}
}

func BenchmarkCut(b *testing.B) {
	f := testFrame(1920, 1080)
	for _, c := range []struct {
		name string
		box  core.Box
		max  int
	}{
		{"400px_noshrink", core.Box{800, 400, 1120, 720}, 768},
		{"600px_noshrink", core.Box{800, 300, 1280, 780}, 768},
		{"1000px_shrunk", core.Box{500, 100, 1300, 900}, 768},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = Cut(f, c.box, c.max)
			}
		})
	}
}

func TestCutImage(t *testing.T) {
	// A 100x80 picture, dark, with a red block at 40..60, 30..50.
	src := image.NewRGBA(image.Rect(0, 0, 100, 80))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 20, 20, 20, 255
	}
	for y := 30; y < 50; y++ {
		for x := 40; x < 60; x++ {
			src.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	got := CutImage(src, core.Box{40, 30, 60, 50}, 0)
	if got == nil || got.Bounds().Dx() != 24 || got.Bounds().Dy() != 24 {
		t.Fatalf("the cut is %v, want 24x24 (the box's 20 plus an eighth each side, edges rounded half to even)", got)
	}
	if c := got.RGBAAt(12, 12); c.R != 255 || c.G != 0 {
		t.Errorf("the middle of the cut is %v, want red", c)
	}
	if c := got.RGBAAt(0, 0); c.R != 20 {
		t.Errorf("the corner of the cut is %v, want the dark surround", c)
	}
	// It is the same square Cut takes from a frame.
	f := &core.Frame{W: 100, H: 80, RGB: make([]byte, 100*80*3)}
	for i, j := 0, 0; i < len(f.RGB); i, j = i+3, j+4 {
		copy(f.RGB[i:i+3], src.Pix[j:j+3])
	}
	want := Cut(f, core.Box{40, 30, 60, 50}, 0)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Error("CutImage and Cut disagree on the same picture")
	}
	// Shrunk to a cap.
	if small := CutImage(src, core.Box{10, 10, 70, 70}, 32); small == nil || small.Bounds().Dx() != 32 {
		t.Errorf("a capped cut is %v, want 32 wide", small)
	}
	// A picture that does not start at 0,0 (a sub-image) is read from its own corner.
	sub := src.SubImage(image.Rect(30, 20, 90, 70)).(*image.RGBA)
	fromSub := CutImage(sub, core.Box{10, 10, 30, 30}, 0)
	if fromSub == nil || !bytes.Equal(fromSub.Pix, got.Pix) {
		t.Error("a cut from a sub-image differs from the same cut of the whole picture")
	}
	if CutImage(nil, core.Box{0, 0, 10, 10}, 0) != nil || CutImage(src, core.Box{math.NaN(), 0, 10, 10}, 0) != nil {
		t.Error("a nil picture or a broken box must give nil")
	}
}
