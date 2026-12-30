package birdid

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"lifercam/internal/core"
)

func TestDetPlanes(t *testing.T) {
	const plane = core.DetSize * core.DetSize
	det := make([]byte, 3*plane)
	// Pixel 0: blue 10, green 20, red 30. Pixel 1: 255, 0, 1. Last pixel: 7, 8, 9.
	copy(det[0:], []byte{10, 20, 30, 255, 0, 1})
	copy(det[3*(plane-1):], []byte{7, 8, 9})
	out, err := DetPlanes(det, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3*plane {
		t.Fatalf("%d values", len(out))
	}
	for _, c := range []struct {
		name string
		i    int
		want float32
	}{
		{"blue of pixel 0", 0, 10}, {"green of pixel 0", plane, 20}, {"red of pixel 0", 2 * plane, 30},
		{"blue of pixel 1", 1, 255}, {"green of pixel 1", plane + 1, 0}, {"red of pixel 1", 2*plane + 1, 1},
		{"blue of the last pixel", plane - 1, 7}, {"green of the last pixel", 2*plane - 1, 8}, {"red of the last pixel", 3*plane - 1, 9},
	} {
		if out[c.i] != c.want {
			t.Errorf("%s = %v, want %v", c.name, out[c.i], c.want)
		}
	}
	// The buffer is reused, and a wrong size is an error.
	again, err := DetPlanes(det, out)
	if err != nil || &again[0] != &out[0] {
		t.Errorf("buffer not reused: %v", err)
	}
	if _, err := DetPlanes(det[:100], nil); err == nil {
		t.Error("a short picture was accepted")
	}
}

// DetPlanes of a letterboxed picture must give the same planes Letterbox gives
// for the same picture, so DetectDet and Detect feed the finder alike.
func TestDetPlanesMatchLetterboxLayout(t *testing.T) {
	src := rgba(64, 32, func(x, y int) [3]uint8 { return [3]uint8{uint8(x), uint8(y * 2), uint8(x + y)} })
	want, r := Letterbox(src, nil)
	if r != 10 {
		t.Fatalf("scale %v", r)
	}
	det := make([]byte, 3*core.DetSize*core.DetSize)
	for i := range det {
		det[i] = padValue
	}
	// Build the same picture by hand from the letterboxed planes: blue, green, red per pixel.
	const plane = core.DetSize * core.DetSize
	for i := 0; i < plane; i++ {
		det[i*3], det[i*3+1], det[i*3+2] = byte(want[i]), byte(want[plane+i]), byte(want[2*plane+i])
	}
	got, err := DetPlanes(det, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("planes differ from Letterbox's")
	}
}

func TestAllow(t *testing.T) {
	l := &Labels{IDs: []string{"a", "b", "c", "d"}}
	a, unknown := l.Allow([]string{"d", "b", "x", "b", "d", "y", "x"})
	if unknown != 2 {
		t.Errorf("unknown = %d, want 2 (x and y, once each)", unknown)
	}
	if !reflect.DeepEqual(a.rows, []int{1, 3}) || a.Len() != 2 {
		t.Errorf("rows %v", a.rows)
	}
	e, unknown := l.Allow(nil)
	if e.Len() != 0 || unknown != 0 {
		t.Errorf("empty list: %d rows, %d unknown", e.Len(), unknown)
	}
}

func TestZeroShotMasked(t *testing.T) {
	text := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0.9, 0.1, 0, 0}
	e := []float32{1, 0, 0, 0} // row 0 is the best match, row 3 the next
	l := &Labels{IDs: []string{"a", "b", "c", "d"}}
	a, _ := l.Allow([]string{"b", "c", "d"}) // row 0 is not allowed
	p, err := ZeroShotMasked(e, text, 4, 10, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p[0] != 0 {
		t.Errorf("a disallowed row has p %v", p[0])
	}
	near(t, "sum over allowed rows", p[1]+p[2]+p[3], 1, 1e-12)
	if best := argmax(p); best != 3 {
		t.Errorf("best allowed row %d, want 3", best)
	}
	// Against a hand softmax over the three allowed rows.
	z := []float64{math.Exp(0), math.Exp(0), math.Exp(9)}
	sum := z[0] + z[1] + z[2]
	for i, r := range []int{1, 2, 3} {
		near(t, "p", p[r], z[i]/sum, 1e-6)
	}
	// nil allows every row and equals ZeroShot.
	all, err := ZeroShotMasked(e, text, 4, 10, nil, nil)
	plain, _ := ZeroShot(e, text, 4, 10, nil)
	if err != nil || !reflect.DeepEqual(all, plain) {
		t.Errorf("nil allowed differs from ZeroShot: %v %v", all, plain)
	}
	// A huge scale cannot make a disallowed row win or overflow.
	p, err = ZeroShotMasked(e, text, 4, 1000, a, p)
	if err != nil || p[0] != 0 || p[3] != 1 {
		t.Errorf("large scale: %v %v", p, err)
	}
	// Nothing allowed, bad sizes and a row outside the table are errors.
	if _, err := ZeroShotMasked(e, text, 4, 10, &Allowed{}, nil); err == nil {
		t.Error("an empty allowed set was accepted")
	}
	if _, err := ZeroShotMasked(e[:3], text, 4, 10, a, nil); err == nil {
		t.Error("a short embedding was accepted")
	}
	if _, err := ZeroShotMasked(e, text, 4, 10, &Allowed{rows: []int{9}}, nil); err == nil {
		t.Error("a row outside the table was accepted")
	}
}

func TestMeanProbs(t *testing.T) {
	m, err := MeanProbs([][]float64{{1, 0, 0}, {0, 0.5, 0.5}, {0.5, 0.5, 0}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{0.5, 1.0 / 3, 1.0 / 6} {
		near(t, "mean", m[i], want, 1e-12)
	}
	if _, err := MeanProbs(nil); err == nil {
		t.Error("no vectors accepted")
	}
	if _, err := MeanProbs([][]float64{{1, 2}, {1}}); err == nil {
		t.Error("uneven vectors accepted")
	}
	// The mean of probability vectors that each sum to 1 sums to 1, and the
	// species two crops agree on beats one a single crop loves.
	a := []float64{0.6, 0.4, 0}
	b := []float64{0, 0.5, 0.5}
	m, _ = MeanProbs([][]float64{a, b})
	near(t, "sum", m[0]+m[1]+m[2], 1, 1e-12)
	if argmax(m) != 1 {
		t.Errorf("mean favours %d, want 1", argmax(m))
	}
}

func TestMeanEmbedding(t *testing.T) {
	m, err := meanEmbedding([][]float32{{1, 0}, {0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "x", float64(m[0]), math.Sqrt2/2, 1e-6)
	near(t, "y", float64(m[1]), math.Sqrt2/2, 1e-6)
	if _, err := meanEmbedding([][]float32{{1, 0}, {-1, 0}}); err == nil {
		t.Error("opposite embeddings (a zero mean) were accepted")
	}
	if _, err := meanEmbedding(nil); err == nil {
		t.Error("no embeddings accepted")
	}
}

func TestTopCandidatesCut(t *testing.T) {
	p := []float64{0.1, 0.4, 0.3, 0.2}
	got := topCandidates(p, []string{"a", "b", "c", "d"}, 2)
	want := []Candidate{{ID: "b", P: 0.4}, {ID: "c", P: 0.3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

// Resize224 of a crop that is wholly inside its picture equals what Crop224
// makes of that rectangle, so NameCrops sees what Classify sees.
func TestResize224EqualsCrop224(t *testing.T) {
	src := rgba(300, 200, func(x, y int) [3]uint8 { return [3]uint8{uint8(x * 7), uint8(y * 3), uint8(x ^ y)} })
	rect := image.Rect(20, 10, 180, 170)
	crop := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		copy(crop.Pix[y*crop.Stride:(y+1)*crop.Stride], src.Pix[(y+rect.Min.Y)*src.Stride+rect.Min.X*4:])
	}
	if cut := CutSquare(src, rect); !reflect.DeepEqual(cut.Pix, crop.Pix) {
		t.Error("CutSquare differs from the hand-cut crop")
	}
	want := Crop224(src, rect)
	got := Resize224(crop)
	if got.Bounds() != want.Bounds() || !reflect.DeepEqual(got.Pix, want.Pix) {
		t.Error("Resize224 differs from Crop224")
	}
	// A crop that is already 224 square and a tiny one both work.
	if g := Resize224(image.NewRGBA(image.Rect(0, 0, 224, 224))); g.Bounds().Dx() != BioSize {
		t.Error("224 crop")
	}
	if g := Resize224(rgba(3, 3, func(x, y int) [3]uint8 { return [3]uint8{1, 2, 3} })); g.Bounds().Dx() != BioSize {
		t.Error("tiny crop")
	}
}

func TestReadSpeciesList(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ids, err := ReadSpeciesList(write("ok.json", `{"ids": ["avibase-00124D98", "avibase-1"], "extra": 1}`))
	if err != nil || !reflect.DeepEqual(ids, []string{"avibase-00124D98", "avibase-1"}) {
		t.Fatalf("%v %v", ids, err)
	}
	for name, body := range map[string]string{
		"empty.json": `{"ids": []}`, "none.json": `{}`, "bad.json": `{`, "space.json": `{"ids": ["has space"]}`,
	} {
		if _, err := ReadSpeciesList(write(name, body)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ReadSpeciesList(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestReadNames(t *testing.T) {
	p := filepath.Join(t.TempDir(), "names.json")
	body := `{"birds": {"avibase-A": {"common": "Northern Cardinal", "scientific": "Cardinalis cardinalis", "family": "Cardinals", "familyLatin": "Cardinalidae"}}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := ReadNames(p)
	if err != nil {
		t.Fatal(err)
	}
	if n.Common("avibase-A") != "Northern Cardinal" || n.Scientific("avibase-A") != "Cardinalis cardinalis" || n.Family("avibase-A") != "Cardinals" {
		t.Errorf("names: %q %q", n.Common("avibase-A"), n.Scientific("avibase-A"))
	}
	if n.Common("nope") != "" || n.Scientific("nope") != "" || n.Len() != 1 {
		t.Error("an unknown id must give an empty name")
	}
	var none *Names
	if none.Common("x") != "" {
		t.Error("nil Names")
	}
	if err := os.WriteFile(p, []byte(`{"birds": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadNames(p); err == nil || !strings.Contains(err.Error(), "no birds") {
		t.Errorf("an empty names file: %v", err)
	}
	if _, err := ReadNames(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestDefaultOptions(t *testing.T) {
	o := DefaultOptions()
	if !o.NoSpin || o.NoArena || o.Threads < 1 || o.Threads > 6 {
		t.Errorf("%+v", o)
	}
	if n := DefaultFinderThreads(); n < 2 || n > 3 {
		t.Errorf("%d threads a finder run", n)
	}
	if n := DefaultMaxFinders(); n < 1 || n > 4 {
		t.Errorf("%d finders at most", n)
	}
}

func TestDetectDetRefusesBadInput(t *testing.T) {
	m := &Model{MinScore: BoxMin}
	if _, err := m.DetectDet(t.Context(), make([]byte, 10), 1); err == nil {
		t.Error("a short picture was accepted")
	}
	if _, err := m.DetectDet(t.Context(), make([]byte, 3*core.DetSize*core.DetSize), 0); err == nil {
		t.Error("a zero scale was accepted")
	}
	// A closed (never opened) model says so instead of crashing.
	if _, err := m.DetectDet(t.Context(), make([]byte, 3*core.DetSize*core.DetSize), 1); err == nil {
		t.Error("a closed model ran")
	}
	if _, err := m.NameCrops(t.Context(), nil, nil, 5); err == nil {
		t.Error("no crops accepted")
	}
	if _, err := m.NameCrops(t.Context(), []*image.RGBA{image.NewRGBA(image.Rect(0, 0, 4, 4))}, nil, 0); err == nil {
		t.Error("topN 0 accepted")
	}
	if _, err := m.NameCrops(t.Context(), []*image.RGBA{image.NewRGBA(image.Rect(0, 0, 4, 4))}, nil, 5); err == nil {
		t.Error("a closed model named a bird")
	}
}
