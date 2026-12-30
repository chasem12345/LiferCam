package capture

import (
	"math"
	"testing"

	"lifercam/internal/core"
)

const (
	leftBox  = "[b0]crop=200:200:0:80,scale=640:640:flags=bicubic,format=bgr24,pad=640:640:0:0:color=0x727272[v0]"
	rightBox = "[b1]crop=240:180:400:0,scale=640:480:flags=bicubic,format=bgr24,pad=640:640:0:0:color=0x727272[v1]"
)

func threeBoxes() []core.Window {
	return []core.Window{
		{X0: 0, Y0: 80.0 / 360, X1: 200.0 / 640, Y1: 280.0 / 360},
		{X0: 400.0 / 640, Y0: 0, X1: 1, Y1: 0.5},
		{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85},
	}
}

func TestSeveralWindowsAreStackedIntoOnePicture(t *testing.T) {
	for n, want := range map[int]string{
		2: "[0:v:0]fps=5,split=3[a][b0][b1];[a]scale=640:360:flags=area[full];" +
			leftBox + ";" + rightBox + ";[v0][v1]vstack=inputs=2[det]",
		3: "[0:v:0]fps=5,split=4[a][b0][b1][b2];[a]scale=640:360:flags=area[full];" +
			leftBox + ";" + rightBox + ";" +
			"[b2]crop=384:216:128:90,scale=640:360:flags=bicubic,format=bgr24,pad=640:640:0:0:color=0x727272[v2];" +
			"[v0][v1][v2]vstack=inputs=3[det]",
	} {
		o := Options{FPS: 5, Windows: threeBoxes()[:n]}
		if got := o.filter(o.geometry(640, 360)); got != want {
			t.Errorf("%d windows: the filter is\n%s\nwant\n%s", n, got, want)
		}
	}
}

func TestAListOfOneWindowIsTheSameAsTheWindow(t *testing.T) {
	win := threeBoxes()[2]
	one, list := Options{FPS: 5, Window: win}, Options{FPS: 5, Windows: []core.Window{win}}
	if a, b := one.geometry(640, 360), list.geometry(640, 360); a != b || one.filter(a) != list.filter(b) {
		t.Errorf("%+v and %+v", a, b)
	}
}

// Each of the stacked pictures maps back to the full frame by its own numbers,
// through the real ffmpeg.
func TestEveryWindowsFinderPictureMapsBackToTheFullFrame(t *testing.T) {
	// One white rectangle, wholly inside the second and third windows and cut
	// by the left edge of the first.
	const bx, by, bw, bh = 150, 120, 40, 30
	path := boxClip(t, "s", "640x360", bx, by, bw, bh)
	windows := []core.Window{
		{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85},
		{X0: 0, Y0: 0, X1: 0.5, Y1: 0.5},
		{X0: 0, Y0: 80.0 / 360, X1: 200.0 / 640, Y1: 280.0 / 360},
	}
	frames, _ := readAll(t, Options{File: path, Windows: windows})
	if len(frames) != 20 {
		t.Fatalf("%d frames", len(frames))
	}
	f := frames[7]
	if f.Views() != 3 {
		t.Fatalf("%d finder pictures", f.Views())
	}
	for i := 0; i < f.Views(); i++ {
		v := f.View(i)
		if len(v.Det) != core.DetSize*core.DetSize*3 {
			t.Fatalf("picture %d: %d bytes", i, len(v.Det))
		}
		vw, vh := v.Covered(f.W, f.H)
		for y := 0; y < core.DetSize; y++ {
			for x := 0; x < core.DetSize; x++ {
				if o := (y*core.DetSize + x) * 3; (x >= vw || y >= vh) && (v.Det[o] != 114 || v.Det[o+1] != 114 || v.Det[o+2] != 114) {
					t.Fatalf("picture %d: padding at (%d,%d) is %v", i, x, y, v.Det[o:o+3])
				}
			}
		}
		x0, y0, x1, y1, ok := bbox(v.Det, core.DetSize, core.DetSize)
		if !ok {
			t.Fatalf("picture %d: the rectangle is not in it", i)
		}
		got := v.InFrame(core.Box{float64(x0) / v.Scale, float64(y0) / v.Scale, float64(x1) / v.Scale, float64(y1) / v.Scale})
		want := core.Box{bx, by, bx + bw, by + bh}
		if i == 0 {
			want = core.Box{math.Max(bx, 128), by, bx + bw, by + bh}
		}
		for k := range got {
			if math.Abs(got[k]-want[k]) > 1+0.5/v.Scale {
				t.Fatalf("picture %d: mapped back to %v, want %v (scale %v)", i, got, want, v.Scale)
			}
		}
	}
}
