package pick

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"testing"
)

// scene renders a smooth-edged pattern at any size: the same scene, so crops
// of different pixel size show the same thing.
func scene(side int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			u, v := float64(x)/float64(side), float64(y)/float64(side)
			a := math.Sin(2*math.Pi*9*u) * math.Sin(2*math.Pi*7*v)
			b := math.Sin(2*math.Pi*23*(u+v)) * 0.5
			g := uint8(128 + 100*math.Max(-1, math.Min(1, 1.5*(a+b))))
			img.SetRGBA(x, y, color.RGBA{g, g, g, 255})
		}
	}
	return img
}

func noise(side int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for i := 0; i < len(img.Pix); i += 4 {
		g := uint8(rng.Intn(256))
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = g, g, g, 255
	}
	return img
}

// blur is a box blur of the given radius.
func blur(src *image.RGBA, r int) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			var sum, n int
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					xx, yy := x+dx, y+dy
					if xx >= b.Min.X && xx < b.Max.X && yy >= b.Min.Y && yy < b.Max.Y {
						sum += int(src.RGBAAt(xx, yy).R)
						n++
					}
				}
			}
			g := uint8(sum / n)
			dst.SetRGBA(x, y, color.RGBA{g, g, g, 255})
		}
	}
	return dst
}

func TestSharpnessBlurScoresLower(t *testing.T) {
	for _, c := range []struct {
		name string
		img  *image.RGBA
	}{
		{"noise", noise(256, 1)},
		{"scene", scene(256)},
	} {
		sharp := Sharpness(c.img)
		soft := Sharpness(blur(c.img, 2))
		softer := Sharpness(blur(c.img, 4))
		t.Logf("%s: sharp %.2f, blur2 %.2f, blur4 %.2f", c.name, sharp, soft, softer)
		if !(soft < sharp/2) || !(softer < soft) {
			t.Errorf("%s: sharp %.2f, blur2 %.2f, blur4 %.2f", c.name, sharp, soft, softer)
		}
	}
}

func TestSharpnessFlat(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	for i := range img.Pix {
		img.Pix[i] = 137
	}
	if s := Sharpness(img); s > 1e-3 {
		t.Errorf("flat picture scored %v", s)
	}
	if Sharpness(nil) != 0 || Sharpness(image.NewRGBA(image.Rect(0, 0, 4, 4))) != 0 {
		t.Error("nil or tiny picture should score 0")
	}
}

func TestSharpnessIgnoresTheBorder(t *testing.T) {
	// Detail only outside the middle 60% does not count.
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 100, 100, 100, 255
	}
	n := noise(200, 2)
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			if x < 36 || x >= 164 || y < 36 || y >= 164 {
				img.SetRGBA(x, y, n.RGBAAt(x, y))
			}
		}
	}
	if s := Sharpness(img); s > 1e-3 {
		t.Errorf("border detail scored %v", s)
	}
}

func TestSharpnessComparableAcrossSizes(t *testing.T) {
	small, big := scene(200), scene(600)
	a, b := Sharpness(small), Sharpness(big)
	rawA, rawB := SharpnessAt(small, 1<<20), SharpnessAt(big, 1<<20)
	t.Logf("normalised %.2f vs %.2f (ratio %.2f); raw %.2f vs %.2f (ratio %.2f)", a, b, a/b, rawA, rawB, rawA/rawB)
	if r := a / b; r < 0.4 || r > 2.5 {
		t.Errorf("normalised ratio %.2f", r)
	}
	if r := rawA / rawB; r < 4 {
		t.Errorf("raw ratio only %.2f: the test scene does not show why normalising is needed", r)
	}
}

func BenchmarkSharpness(b *testing.B) {
	for _, side := range []int{200, 400, 768} {
		img := scene(side)
		b.Run(fmt.Sprintf("%dpx", side), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = Sharpness(img)
			}
		})
	}
}
