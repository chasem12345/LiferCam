package birdid

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"reflect"
	"testing"
)

// The expected numbers in this file are copied by hand from LiferList's
// server tests for the pipeline, which are the truth.

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v, want %v (tolerance %g)", what, got, want, tol)
	}
}

func TestLetterboxGeometry(t *testing.T) {
	for _, c := range []struct {
		w, h   int
		r      float64
		rw, rh int
	}{
		{1600, 1200, 0.4, 640, 480},
		{1200, 1600, 0.4, 480, 640},
		{300, 200, 640.0 / 300, 640, 426},
		{588, 611, 640.0 / 611, 615, 640},
		{3000, 200, 640.0 / 3000, 640, 42},
	} {
		r, w, h := LetterboxGeometry(c.w, c.h)
		near(t, fmt.Sprintf("%dx%d r", c.w, c.h), r, c.r, 1e-12)
		if w != c.rw || h != c.rh {
			t.Errorf("%dx%d resized to %dx%d, want %dx%d", c.w, c.h, w, h, c.rw, c.rh)
		}
	}
	if _, _, h := LetterboxGeometry(100000, 1); h != 1 {
		t.Errorf("100000x1 height %d, want 1", h)
	}
	if _, w, _ := LetterboxGeometry(1, 100000); w != 1 {
		t.Errorf("1x100000 width %d, want 1", w)
	}
}

func rgba(w, h int, px func(x, y int) [3]uint8) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := px(x, y)
			m.SetRGBA(x, y, color.RGBA{p[0], p[1], p[2], 255})
		}
	}
	return m
}

// The Go Letterbox resizes itself, so the TypeScript cases (an already resized
// image pasted on the canvas) use photos whose resize is the identity: a long
// side of exactly 640.
func TestLetterboxCanvas(t *testing.T) {
	const plane = 640 * 640
	// 640x320 of one colour: top half the colour (BGR), the rest 114.
	out, r := Letterbox(rgba(640, 320, func(x, y int) [3]uint8 { return [3]uint8{10, 20, 30} }), nil)
	if r != 1 || len(out) != 3*plane {
		t.Fatalf("r %v len %d", r, len(out))
	}
	if out[0] != 30 || out[plane] != 20 || out[2*plane] != 10 {
		t.Errorf("B, G, R planes at the corner = %v %v %v, want 30 20 10", out[0], out[plane], out[2*plane])
	}
	if out[320*640] != 114 || out[plane+320*640] != 114 || out[2*plane+640*640-1] != 114 || out[3*plane-1] != 114 {
		t.Errorf("padding below the image is not 114")
	}
	// 320x640: padding to the right.
	out, _ = Letterbox(rgba(320, 640, func(x, y int) [3]uint8 { return [3]uint8{10, 20, 30} }), out)
	if out[319] != 30 || out[320] != 114 || out[plane+321] != 114 || out[2*plane+639] != 114 {
		t.Errorf("padding right of the image is not 114: %v %v", out[319], out[320])
	}
	// Pixel (x, y) is at row y, column x of each plane.
	out, _ = Letterbox(rgba(640, 2, func(x, y int) [3]uint8 {
		return [3]uint8{uint8(x%250 + 1), uint8(y + 1), uint8((100 + x + 3*y) % 256)}
	}), out)
	at := 1*640 + 2 // pixel (2, 1): R 3, G 2, B 105
	if out[at] != 105 || out[plane+at] != 2 || out[2*plane+at] != 3 {
		t.Errorf("pixel (2,1) = B %v G %v R %v, want 105 2 3", out[at], out[plane+at], out[2*plane+at])
	}
	if out[2*640+0] != 114 || out[641*2] == 0 {
		t.Errorf("below the image = %v, want 114", out[2*640])
	}
}

// yoloxTensor sets rows of the 8400 x 85 detector output.
func yoloxTensor(rows map[int]map[int]float32) []float32 {
	t := make([]float32, yoloxAnchors*yoloxValues)
	for idx, v := range rows {
		for k, x := range v {
			t[idx*yoloxValues+k] = x
		}
	}
	return t
}

func anchorAt(stride, x, y int) int {
	switch stride {
	case 8:
		return y*80 + x
	case 16:
		return 6400 + y*40 + x
	}
	return 8000 + y*20 + x
}

// bird is the row that decodes to a box of centre (cx, cy) and size w x h at
// the given anchor.
func bird(cx, cy, w, h float64, stride, gx, gy int, obj, cls float64) map[int]float32 {
	s := float64(stride)
	return map[int]float32{
		0: float32(cx/s - float64(gx)), 1: float32(cy/s - float64(gy)),
		2: float32(math.Log(w / s)), 3: float32(math.Log(h / s)),
		4: float32(obj), 5 + birdClass: float32(cls),
	}
}

func TestYoloxDecode(t *testing.T) {
	out := yoloxTensor(map[int]map[int]float32{
		anchorAt(8, 5, 7):    bird(44, 60, 40, 32, 8, 5, 7, 0.9, 0.8),         // 0.72
		anchorAt(16, 30, 2):  bird(490, 40, 64, 48, 16, 30, 2, 0.5, 0.5),      // 0.25
		anchorAt(32, 10, 12): bird(330, 400, 128, 160, 32, 10, 12, 0.95, 0.9), // 0.855
	})
	const r = 0.5
	d, err := DecodeYOLOX(out, r)
	if err != nil {
		t.Fatal(err)
	}
	if len(d) != 3 {
		t.Fatalf("%d detections, want 3", len(d))
	}
	// best first (NMS order), across the three strides
	for i, want := range []string{"0.855", "0.720", "0.250"} {
		if got := fmt.Sprintf("%.3f", d[i].Score); got != want {
			t.Errorf("score %d = %s, want %s", i, got, want)
		}
	}
	want := []Box{
		{(330 - 64) / r, (400 - 80) / r, (330 + 64) / r, (400 + 80) / r},
		{(44 - 20) / r, (60 - 16) / r, (44 + 20) / r, (60 + 16) / r},
		{(490 - 32) / r, (40 - 24) / r, (490 + 32) / r, (40 + 24) / r},
	}
	for i := range want {
		for j := 0; j < 4; j++ {
			near(t, fmt.Sprintf("box %d edge %d", i, j), d[i].Box[j], want[i][j], 1e-3)
		}
	}
}

func TestYoloxDecodeIgnoresOtherClassesAndLowScores(t *testing.T) {
	out := yoloxTensor(map[int]map[int]float32{
		100: {4: 0.99, 5: 0.99, 2: 1, 3: 1},            // person only: bird = 0
		200: {4: 0.1, 5 + birdClass: 0.09, 2: 1, 3: 1}, // 0.009 < 0.01
		300: {4: 0.1, 5 + birdClass: 0.1, 2: 1, 3: 1},  // 0.01 (kept: >=)
	})
	d, err := DecodeYOLOX(out, 1)
	if err != nil || len(d) != 1 {
		t.Fatalf("got %d detections, err %v, want 1", len(d), err)
	}
	near(t, "score", d[0].Score, 0.01, 1e-6)
}

func TestYoloxDecodeEmptyAndWrongSize(t *testing.T) {
	d, err := DecodeYOLOX(make([]float32, yoloxAnchors*yoloxValues), 1)
	if err != nil || len(d) != 0 {
		t.Errorf("empty tensor: %d detections, err %v", len(d), err)
	}
	if _, err := DecodeYOLOX(make([]float32, 10), 1); err == nil {
		t.Error("a tensor of 10 values was accepted")
	}
}

func TestYoloxDecodeRunsNMS(t *testing.T) {
	out := yoloxTensor(map[int]map[int]float32{
		anchorAt(32, 10, 10): bird(330, 330, 200, 200, 32, 10, 10, 0.9, 0.9),
		anchorAt(32, 11, 10): bird(340, 330, 200, 200, 32, 11, 10, 0.8, 0.8), // IoU ~ 0.9 with the first
	})
	d, _ := DecodeYOLOX(out, 1)
	if len(d) != 1 {
		t.Errorf("%d boxes, want 1", len(d))
	}
}

// A decode golden with planted anchors on all three strides: a close pair that
// NMS merges, a pair just under the 0.45 overlap that it keeps, and the order
// and the divide by r of everything that survives.
func TestYoloxDecodeGolden(t *testing.T) {
	// Stride 32, 100 x 100 boxes. Centre distance d on one axis gives
	// IoU = (100-d)/(100+d): d = 31 -> 0.527 (merged), d = 38 -> 0.4493 (kept).
	out := yoloxTensor(map[int]map[int]float32{
		anchorAt(32, 3, 3):  bird(100, 100, 100, 100, 32, 3, 3, 1, 0.9), // 0.9, strongest
		anchorAt(32, 4, 3):  bird(131, 100, 100, 100, 32, 4, 3, 1, 0.8), // 0.8, IoU 0.527 with the first: dropped
		anchorAt(32, 5, 3):  bird(138, 100, 100, 100, 32, 5, 3, 1, 0.7), // 0.7, IoU 0.4493 with the first: kept
		anchorAt(8, 70, 70): bird(565, 565, 30, 30, 8, 70, 70, 1, 0.6),  // 0.6, far away, stride 8
		anchorAt(16, 2, 38): bird(40, 610, 60, 60, 16, 2, 38, 0.5, 1),   // 0.5, far away, stride 16
	})
	const r = 0.8
	d, err := DecodeYOLOX(out, r)
	if err != nil {
		t.Fatal(err)
	}
	wantScores := []float64{0.9, 0.7, 0.6, 0.5}
	wantBoxes := []Box{
		{50, 50, 150, 150}, {88, 50, 188, 150}, {550, 550, 580, 580}, {10, 580, 70, 640},
	}
	if len(d) != len(wantScores) {
		t.Fatalf("%d boxes, want %d: %+v", len(d), len(wantScores), d)
	}
	for i := range d {
		near(t, fmt.Sprintf("score %d", i), d[i].Score, wantScores[i], 1e-6)
		for j := 0; j < 4; j++ {
			near(t, fmt.Sprintf("box %d edge %d", i, j), d[i].Box[j], wantBoxes[i][j]/r, 1e-4)
		}
	}
}

func TestNMS(t *testing.T) {
	A := Box{0, 0, 10, 10}
	exact, above := Box{0, 0, 10, 4.5}, Box{0, 0, 10, 4.6} // IoU 0.45 and 0.46 with A
	if got := nms([]Box{A, exact}, []float64{0.9, 0.8}); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Errorf("overlap exactly 0.45: kept %v, want [0 1]", got)
	}
	if got := nms([]Box{A, above}, []float64{0.9, 0.8}); !reflect.DeepEqual(got, []int{0}) {
		t.Errorf("overlap 0.46: kept %v, want [0]", got)
	}
	// Huge boxes: the 1e-9 in the divisor vanishes, so the ratio is exactly 0.45 and only <= keeps it.
	bigA, bigB := Box{0, 0, 1e6, 1e6}, Box{0, 0, 1e6, 0.45e6}
	if got := nms([]Box{bigA, bigB}, []float64{0.9, 0.8}); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Errorf("ratio exactly 0.45 (huge boxes): kept %v, want [0 1]", got)
	}
	far := Box{100, 100, 110, 110}
	if got := nms([]Box{far, A, {100, 100, 110, 110}}, []float64{0.5, 0.9, 0.5}); !reflect.DeepEqual(got, []int{1, 0}) {
		t.Errorf("best first, ties by index: %v, want [1 0]", got)
	}
	if got := nms([]Box{{0, 0, 10, 6}, A}, []float64{0.3, 0.3}); !reflect.DeepEqual(got, []int{0}) {
		t.Errorf("equal scores: %v, want [0]", got)
	}
	b, c := Box{0, 2, 10, 12}, Box{0, 4, 10, 14} // greedy: against a KEPT box only
	if got := nms([]Box{A, b, c}, []float64{0.9, 0.8, 0.7}); !reflect.DeepEqual(got, []int{0, 2}) {
		t.Errorf("greedy: %v, want [0 2]", got)
	}
}

func TestPickBox(t *testing.T) {
	det := func(s float64, b Box) Detection { return Detection{Score: s, Box: b} }
	small, big := det(0.95, Box{10, 10, 60, 60}), det(0.4, Box{100, 100, 500, 400})
	if got, ok := PickBox([]Detection{small, big}, 1000, 800, 0.1); !ok || got != big {
		t.Errorf("largest, not best: %+v %v", got, ok)
	}
	if _, ok := PickBox([]Detection{det(0.0999, Box{0, 0, 50, 50})}, 100, 100, 0.1); ok {
		t.Error("0.0999 passed a 0.1 gate")
	}
	if got, ok := PickBox([]Detection{det(0.1, Box{0, 0, 50, 50})}, 100, 100, 0.1); !ok || got.Score != 0.1 {
		t.Errorf("exactly the gate: %+v %v", got, ok)
	}
	if _, ok := PickBox(nil, 100, 100, 0.1); ok {
		t.Error("an empty list gave a box")
	}
	outside, inside := det(0.9, Box{-50, -50, 150, 150}), det(0.9, Box{10, 10, 150, 150})
	if got, ok := PickBox([]Detection{outside, inside}, 100, 100, 0.1); !ok || got.Box != (Box{0, 0, 100, 100}) || got.Score != 0.9 {
		t.Errorf("clipped: %+v", got)
	}
	if _, ok := PickBox([]Detection{det(0.9, Box{200, 200, 300, 300})}, 100, 100, 0.1); ok {
		t.Error("a box with no area left was picked")
	}
	a, b := det(0.5, Box{0, 0, 10, 10}), det(0.9, Box{20, 20, 30, 30})
	if got, _ := PickBox([]Detection{a, b}, 100, 100, 0.1); got != a {
		t.Errorf("ties keep the first: %+v", got)
	}
}

func TestRoundHalfEven(t *testing.T) {
	for _, c := range []struct{ x, want float64 }{
		{0.5, 0}, {1.5, 2}, {2.5, 2}, {3.5, 4}, {87.5, 88}, {86.5, 86}, {-0.5, 0}, {-1.5, -2}, {-2.5, -2},
		{0.49, 0}, {0.51, 1}, {2.4999, 2}, {-3.2, -3}, {7, 7},
		// just beside a half
		{math.Nextafter(0.5, 0), 0}, {math.Nextafter(0.5, 1), 1},
		{math.Nextafter(2.5, 2), 2}, {math.Nextafter(2.5, 3), 3},
		{math.Nextafter(-2.5, -3), -3}, {math.Nextafter(-2.5, -2), -2},
		{math.Nextafter(-0.5, -1), -1}, {math.Nextafter(-0.5, 0), 0},
		{1e15 + 0.5, 1e15}, {1e15 + 1.5, 1e15 + 2}, {-1e15 - 0.5, -1e15}, {0, 0},
	} {
		if got := RoundHalfEven(c.x); got != c.want {
			t.Errorf("RoundHalfEven(%v) = %v, want %v", c.x, got, c.want)
		}
	}
}

func TestSquareCropRect(t *testing.T) {
	r := func(a, b, c, d int) image.Rectangle { return image.Rect(a, b, c, d) }
	for _, c := range []struct {
		name string
		box  Box
		w, h int
		want image.Rectangle
	}{
		{"centred", Box{400, 300, 600, 500}, 1600, 1200, r(375, 275, 625, 525)},
		{"longest side decides", Box{400, 300, 600, 380}, 1600, 1200, r(375, 215, 625, 465)},
		{"shifted at the top-left edge", Box{0, 0, 200, 100}, 1600, 1200, r(0, 0, 250, 250)},
		{"shifted at the bottom-right edge", Box{1500, 1100, 1600, 1200}, 1600, 1200, r(1475, 1075, 1600, 1200)},
		{"black margin above and below", Box{0, 0, 300, 200}, 300, 200, r(0, -50, 300, 250)},
		{"black margin left and right", Box{0, 0, 200, 300}, 200, 300, r(-50, 0, 250, 300)},
		{"half to even (88, 212)", Box{100, 100, 200, 200}, 1000, 1000, r(88, 88, 212, 212)},
		{"half to even (86, 212)", Box{99, 99, 199, 199}, 1000, 1000, r(86, 86, 212, 212)},
		{"user box [400 300 1200 900]", Box{400, 300, 1200, 900}, 1600, 1200, r(300, 100, 1300, 1100)},
	} {
		if got := SquareCropRect(c.box, c.w, c.h); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Crop224 on a rectangle that is already 224 px square is not resized, so the
// pixels can be checked: copied inside the photo, black outside.
func TestCrop224BlackOutside(t *testing.T) {
	src := rgba(4, 3, func(x, y int) [3]uint8 { return [3]uint8{uint8(10 + x), uint8(20 + y), 30} })
	out := Crop224(src, image.Rect(-1, -2, 223, 222))
	px := func(x, y int) color.RGBA { return out.RGBAAt(x, y) }
	if got := px(1, 2); got != (color.RGBA{10, 20, 30, 255}) {
		t.Errorf("first photo pixel at (1,2) = %v", got)
	}
	if got := px(4, 4); got != (color.RGBA{13, 22, 30, 255}) {
		t.Errorf("last photo pixel at (4,4) = %v", got)
	}
	for _, p := range [][2]int{{0, 0}, {0, 5}, {5, 5}, {100, 100}, {223, 223}} {
		if got := px(p[0], p[1]); got != (color.RGBA{0, 0, 0, 255}) {
			t.Errorf("outside pixel %v = %v, want opaque black", p, got)
		}
	}
	// nothing overlaps
	out = Crop224(src, image.Rect(10, 10, 234, 234))
	if got := px(0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("no overlap: %v", got)
	}
}

func TestBioTensor(t *testing.T) {
	const plane = BioSize * BioSize
	want := func(v uint8, c int) float32 {
		return float32((float64(v)/255 - clipMean[c]) / clipStd[c])
	}
	m := rgba(BioSize, BioSize, func(x, y int) [3]uint8 { return [3]uint8{0, 51, 255} })
	out := BioTensor(m, nil)
	if len(out) != 3*plane {
		t.Fatalf("len %d", len(out))
	}
	for c, v := range []uint8{0, 51, 255} {
		for _, i := range []int{0, plane - 1} {
			if out[c*plane+i] != want(v, c) {
				t.Errorf("plane %d index %d = %v, want %v", c, i, out[c*plane+i], want(v, c))
			}
		}
	}
	m = rgba(BioSize, BioSize, func(x, y int) [3]uint8 {
		if x == 7 && y == 5 {
			return [3]uint8{10, 20, 30}
		}
		return [3]uint8{}
	})
	out = BioTensor(m, out)
	at := 5*BioSize + 7
	for c, v := range []uint8{10, 20, 30} {
		if out[c*plane+at] != want(v, c) {
			t.Errorf("pixel (7,5) channel %d = %v, want %v", c, out[c*plane+at], want(v, c))
		}
	}
	if out[at+1] != want(0, 0) {
		t.Errorf("neighbour = %v", out[at+1])
	}
}

func TestL2Normalise(t *testing.T) {
	v := []float32{3, 0, 4}
	if err := L2Normalise(v); err != nil {
		t.Fatal(err)
	}
	if v[0] != float32(0.6) || v[1] != 0 || v[2] != float32(0.8) {
		t.Errorf("got %v, want [0.6 0 0.8]", v)
	}
	if err := L2Normalise([]float32{0, 0, 0}); err == nil {
		t.Error("a zero vector was accepted")
	}
	if err := L2Normalise([]float32{1, float32(math.NaN())}); err == nil {
		t.Error("a NaN vector was accepted")
	}
	if err := L2Normalise([]float32{float32(math.Inf(1)), 1}); err == nil {
		t.Error("an infinite vector was accepted")
	}
}

func TestZeroShot(t *testing.T) {
	text := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0}
	e := []float32{1, 0.5, 0, 0}
	if err := L2Normalise(e); err != nil {
		t.Fatal(err)
	}
	p, err := ZeroShot(e, text, 4, 10, nil)
	if err != nil || len(p) != 3 {
		t.Fatalf("%v %v", p, err)
	}
	near(t, "sum", p[0]+p[1]+p[2], 1, 1e-12)
	z := []float64{math.Exp(10 * float64(e[0])), math.Exp(10 * float64(e[1])), 1}
	sum := z[0] + z[1] + z[2]
	for r := range p {
		near(t, fmt.Sprintf("p[%d]", r), p[r], z[r]/sum, 1e-6)
	}
	if !(p[0] > p[1] && p[1] > p[2]) {
		t.Errorf("order %v", p)
	}
	// no overflow at a large scale
	p, err = ZeroShot([]float32{1, 0, 0, 0}, text, 4, 1000, nil)
	if err != nil || p[0] != 1 || p[1] != 0 {
		t.Errorf("large scale: %v %v", p, err)
	}
	if _, err := ZeroShot([]float32{1, 0, 0}, text, 4, 1, nil); err == nil {
		t.Error("a short embedding was accepted")
	}
	if _, err := ZeroShot([]float32{1, 0, 0, 0}, make([]float32, 6), 4, 1, nil); err == nil {
		t.Error("a text table that does not fit was accepted")
	}
}

func cands(p []float64, ids []string) []Candidate {
	rows := make([]Candidate, len(p))
	for i := range p {
		rows[i] = Candidate{ID: ids[i], P: p[i]}
	}
	return rows
}

func TestTopK(t *testing.T) {
	ids := func(n int) []string {
		s := make([]string, n)
		for i := range s {
			s[i] = fmt.Sprintf("id%03d", i)
		}
		return s
	}
	got := TopK([]float64{0.12344, 0.12344, 0.5, 0.123449}, []string{"b", "a", "c", "d"})
	want := []Candidate{{ID: "c", P: 0.5}, {ID: "d", P: 0.1234}, {ID: "a", P: 0.1234}, {ID: "b", P: 0.1234}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rank: %v, want %v", got, want)
	}
	if got := TopK([]float64{0.3, 0.3}, []string{"b", "a"}); got[0].ID != "a" || got[1].ID != "b" {
		t.Errorf("tie by id: %v", got)
	}
	// cut at 50
	n := 80
	p := make([]float64, n)
	for i := range p {
		p[i] = 0.012 - float64(i)*0.00005
	}
	got = TopK(p, ids(n))
	if len(got) != 50 || got[0] != (Candidate{ID: "id000", P: 0.012}) {
		t.Errorf("cap: %d first %v", len(got), got[0])
	}
	if got := TopK([]float64{0.00004, 0.00006}, []string{"a", "b"}); !reflect.DeepEqual(got, []Candidate{{ID: "b", P: 0.0001}}) {
		t.Errorf("rounds to zero ends the list: %v", got)
	}
	if got := TopK([]float64{1.00004}, []string{"a"}); !reflect.DeepEqual(got, []Candidate{{ID: "a", P: 1}}) {
		t.Errorf("cap at 1: %v", got)
	}
	if got := TopK(nil, nil); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
	if got := TopK([]float64{0, 0.00001}, []string{"a", "b"}); len(got) != 0 {
		t.Errorf("all round to zero: %v", got)
	}
	// 11,172 rows of a softmax, sorted best first
	rows := 11172
	z := make([]float64, rows)
	hi := math.Inf(-1)
	for i := range z {
		z[i] = math.Sin(float64(i)*12.9898) * 6
		hi = math.Max(hi, z[i])
	}
	sum := 0.0
	for i := range z {
		z[i] = math.Exp(z[i] - hi)
		sum += z[i]
	}
	best := 0
	for i := range z {
		z[i] /= sum
		if z[i] > z[best] {
			best = i
		}
	}
	got = TopK(z, ids(rows))
	if len(got) == 0 || len(got) > 50 || got[0].ID != ids(rows)[best] {
		t.Fatalf("softmax: %d rows, first %v", len(got), got[0])
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].P < got[i].P {
			t.Errorf("not sorted at %d", i)
		}
	}
}

func TestTopKEqualsStoredTopK(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	check := func(name string, p []float64, ids []string) {
		t.Helper()
		got, want := TopK(p, ids), storedTopK(cands(p, ids))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: TopK differs from StoredTopK:\n got %v\nwant %v", name, got, want)
		}
	}
	// random softmaxes of different sizes and sharpness
	for trial := 0; trial < 30; trial++ {
		n := []int{1, 5, 49, 50, 51, 300, 11172}[trial%7]
		scale := float64(1 + trial)
		z := make([]float64, n)
		hi := math.Inf(-1)
		for i := range z {
			z[i] = rng.NormFloat64() * scale / 4
			hi = math.Max(hi, z[i])
		}
		sum := 0.0
		for i := range z {
			z[i] = math.Exp(z[i] - hi)
			sum += z[i]
		}
		ids := make([]string, n)
		for i := range z {
			z[i] /= sum
			ids[i] = fmt.Sprintf("avibase-%08X", rng.Intn(1<<30)+i)
		}
		check(fmt.Sprintf("random %d", trial), z, ids)
	}
	// tie-heavy: few distinct values, ids in scrambled order, values at rounding edges
	vals := []float64{0.2, 0.2 + 1e-12, 0.00005, 0.00004999, 0.123449, 0.12345, 1, 1.00004, 0, 0.0001}
	for trial := 0; trial < 20; trial++ {
		n := 60 + trial*7
		p := make([]float64, n)
		ids := make([]string, n)
		for i := range p {
			p[i] = vals[rng.Intn(len(vals))]
		}
		// unique ids so the order is fully decided (StoredTopK and TopK both stable otherwise)
		for i := range ids {
			ids[i] = fmt.Sprintf("t%04d", (i*37+trial)%n+1000*(i/n))
		}
		check(fmt.Sprintf("ties %d", trial), p, ids)
		// duplicate ids with equal p: stable order must agree too
		dup := make([]string, n)
		for i := range dup {
			dup[i] = fmt.Sprintf("d%d", i%3)
		}
		check(fmt.Sprintf("dup ids %d", trial), p, dup)
	}
}
