package birdid

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/core"
	"lifercam/internal/ort"
)

func TestDetPlanesRGB(t *testing.T) {
	det := make([]byte, 3*YoloxSize*YoloxSize)
	det[0], det[1], det[2] = 10, 20, 255 // blue, green, red of the first pixel
	last := len(det) - 3
	det[last], det[last+1], det[last+2] = 255, 0, 51
	out, err := DetPlanesRGB(det, nil)
	if err != nil {
		t.Fatal(err)
	}
	const plane = YoloxSize * YoloxSize
	if len(out) != 3*plane {
		t.Fatalf("%d values", len(out))
	}
	for i, want := range map[int]float32{
		0: 1, plane: float32(20) / 255, 2 * plane: float32(10) / 255,
		plane - 1: float32(51) / 255, 2*plane - 1: 0, 3*plane - 1: 1,
	} {
		if out[i] != want {
			t.Errorf("value %d is %v, want %v", i, out[i], want)
		}
	}
	again, err := DetPlanesRGB(det, out)
	if err != nil || &again[0] != &out[0] {
		t.Error("a buffer that was large enough was not used again")
	}
	if _, err := DetPlanesRGB(det[:100], nil); err == nil {
		t.Error("a short picture was taken")
	}
}

// The photo path gives the same picture as Letterbox, red first and 0..1.
func TestLetterboxRGB(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{200, 100, 50, 255})
	}
	out, r := letterboxRGB(img, nil)
	if r != 10 {
		t.Fatalf("scale %v", r)
	}
	const plane = YoloxSize * YoloxSize
	for c, want := range []float32{200.0 / 255, 100.0 / 255, 50.0 / 255} {
		if got := out[c*plane]; got != want {
			t.Errorf("plane %d is %v, want %v", c, got, want)
		}
		// Below the picture: the grey padding.
		if got := out[c*plane+plane-1]; got != float32(padValue)/255 {
			t.Errorf("plane %d pads with %v", c, got)
		}
	}
}

// manyHead makes an empty one-to-many answer and a function that puts a box in
// it with a score for one class.
func manyHead() ([]float32, func(i int, cx, cy, w, h float32, class int, score float32)) {
	out := make([]float32, yolo26Values*yoloxAnchors)
	return out, func(i int, cx, cy, w, h float32, class int, score float32) {
		for c, v := range []float32{cx, cy, w, h} {
			out[c*yoloxAnchors+i] = v
		}
		out[(4+class)*yoloxAnchors+i] = score
	}
}

func TestDecodeYOLO26OneToMany(t *testing.T) {
	out, put := manyHead()
	put(0, 100, 100, 40, 20, birdClass, 0.5)
	put(1, 101, 100, 40, 20, birdClass, 0.8)    // the same bird: overlaps box 0
	put(2, 300, 200, 10, 10, birdClass, 0.3)    // another bird
	put(3, 500, 500, 50, 50, 0, 0.9)            // a person
	put(4, 500, 300, 50, 50, birdClass, 0.005)  // below the floor
	put(8399, 600, 620, 20, 20, birdClass, 0.2) // the last box of all
	dets, err := DecodeYOLO26(out, []int64{1, 84, 8400}, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	want := []Detection{
		{Score: float64(float32(0.8)), Box: Box{162, 180, 242, 220}},
		{Score: float64(float32(0.3)), Box: Box{590, 390, 610, 410}},
		{Score: float64(float32(0.2)), Box: Box{1180, 1220, 1220, 1260}},
	}
	if !slices.Equal(dets, want) {
		t.Fatalf("got %v\nwant %v", dets, want)
	}
}

func TestDecodeYOLO26OneToOne(t *testing.T) {
	out := []float32{
		10, 20, 30, 40, 0.4, birdClass,
		50, 60, 70, 80, 0.9, birdClass,
		10, 20, 30, 40, 0.95, 0, // a person
		1, 2, 3, 4, 0.005, birdClass, // below the floor
		11, 21, 31, 41, 0.3, birdClass, // overlaps the first: left alone
	}
	dets, err := DecodeYOLO26(out, []int64{1, 5, 6}, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []Detection{
		{Score: float64(float32(0.9)), Box: Box{25, 30, 35, 40}},
		{Score: float64(float32(0.4)), Box: Box{5, 10, 15, 20}},
		{Score: float64(float32(0.3)), Box: Box{5.5, 10.5, 15.5, 20.5}},
	}
	if !slices.Equal(dets, want) {
		t.Fatalf("got %v\nwant %v", dets, want)
	}
}

func TestDecodeYOLO26WrongShape(t *testing.T) {
	for _, shape := range [][]int64{nil, {1, 8400, 85}, {1, 8400, 84}, {2, 84, 8400}, {1, 300, 7}, {1, 0, 6}, {84, 8400}} {
		if _, err := DecodeYOLO26(make([]float32, 1800), shape, 1); err == nil {
			t.Errorf("shape %v was taken", shape)
		}
	}
	if _, err := DecodeYOLO26(make([]float32, 10), []int64{1, 300, 6}, 1); err == nil {
		t.Error("too few values were taken")
	}
}

// With nothing asked for, the finder is still yolox_s.onnx from the models
// folder; another one is only the file that was named.
func TestFinderChoice(t *testing.T) {
	for _, kind := range []string{"", FinderYOLOX} {
		d := fakeModelDir(t, 3)
		os.Remove(filepath.Join(d, DetectorFile))
		_, err := LoadWith(d, Options{FinderKind: kind})
		if err == nil || err.Error() != "The bird finder file "+DetectorFile+" is not in "+d+"." {
			t.Errorf("kind %q: %v", kind, err)
		}
	}
	for _, c := range []struct {
		o    Options
		want string
	}{
		{Options{FinderKind: FinderYOLO26}, "needs its model file"},
		{Options{FinderKind: "yolov3"}, "no kind of bird finder"},
		{Options{FinderModel: filepath.Join(t.TempDir(), "other.onnx"), FinderKind: FinderYOLO26}, "The bird finder file other.onnx is not in"},
	} {
		_, err := LoadWith(fakeModelDir(t, 3), c.o)
		if err == nil || !strings.Contains(err.Error(), c.want) || !errors.Is(err, ErrModelFiles) {
			t.Errorf("%+v: error %v, want %q", c.o, err, c.want)
		}
	}
}

// Naming yolox_s.onnx outright changes nothing about what is found, or about
// the stamp. Needs LIFERCAM_MODELS.
func TestDefaultFinderUnchanged(t *testing.T) {
	a := realModel(t)
	dir := os.Getenv("LIFERCAM_MODELS")
	b, err := LoadWith(dir, Options{Options: DefaultOptions(), FinderModel: filepath.Join(dir, DetectorFile), FinderKind: FinderYOLOX})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.yolo26 || b.yolo26 || a.Stamp() != b.Stamp() {
		t.Fatalf("stamps %q and %q", a.Stamp(), b.Stamp())
	}
}

// Loads a real YOLO26 file: LIFERCAM_FINDER_TRY names the .onnx. With
// LIFERCAM_TEST_PHOTOS too, it must find the bird in most of the pictures, at
// the same place by the photo path and by the frame path.
func TestRealYOLO26(t *testing.T) {
	path := os.Getenv("LIFERCAM_FINDER_TRY")
	if path == "" {
		t.Skip("LIFERCAM_FINDER_TRY is not set")
	}
	// Only the finder side of a model: no namer is needed.
	m := &Model{MinScore: BoxMin, yolo26: true, detPath: path, detOpts: ort.Options{Threads: DefaultFinderThreads(), NoSpin: true},
		limit: 1, free: make(chan *finder, 1), done: make(chan struct{})}
	defer m.Close()
	ctx := context.Background()
	f, err := m.borrow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = m.checkFinder(f.s.(*ort.Session))
	m.give(f)
	if err != nil {
		t.Fatal(err)
	}
	grey := make([]byte, 3*core.DetSize*core.DetSize)
	for i := range grey {
		grey[i] = padValue
	}
	if dets, err := m.DetectDet(ctx, grey, 1); err != nil || len(dets) != 0 {
		t.Fatalf("an empty picture: %v %v", dets, err)
	}

	dir := os.Getenv("LIFERCAM_TEST_PHOTOS")
	if dir == "" {
		return
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	seen, found := 0, 0
	for _, file := range files {
		img, err := loadPicture(file)
		if err != nil {
			continue
		}
		seen++
		dets, best, err := m.Detect(ctx, img)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: best %v, %d boxes", filepath.Base(file), best, len(dets))
		if best >= BoxMin {
			found++
		}
	}
	if seen > 0 && found*2 < seen {
		t.Errorf("a bird was found in %d of %d pictures", found, seen)
	}
}
