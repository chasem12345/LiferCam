package capture

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"lifercam/internal/core"
)

// The filter of a camera with no window, as it was before there were windows.
const noWindowFilter = "[0:v:0]fps=5,scale=1920:1080:flags=area,split=2[full][d];" +
	"[d]scale=640:360:flags=area,format=bgr24,pad=640:640:0:0:color=0x727272[det]"

func TestNoWindowAsksFFmpegForExactlyWhatItDidBefore(t *testing.T) {
	want := geom{w: 1920, h: 1080, dw: 640, dh: 360, scale: 640.0 / 1920}
	for name, w := range map[string]core.Window{"absent": {}, "the whole picture": {X1: 1, Y1: 1}} {
		o := Options{FPS: 5, Window: w}
		g := o.geometry(1920, 1080)
		if g != want {
			t.Errorf("%s: %+v, want %+v", name, g, want)
		}
		if got := o.filter(g); got != noWindowFilter {
			t.Errorf("%s: the filter is\n%s\nwant\n%s", name, got, noWindowFilter)
		}
	}
}

func TestAWindowIsCroppedEvenAndFillsTheFinderPicture(t *testing.T) {
	cases := []struct {
		name       string
		w, h, maxW int
		win        core.Window
		want       geom
		filter     string
	}{
		{"enlarged", 640, 360, 0, core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85},
			geom{w: 640, h: 360, dw: 640, dh: 360, scale: 640.0 / 384, cx: 128, cy: 90, cw: 384, ch: 216, offX: 128, offY: 90},
			"[b]crop=384:216:128:90,scale=640:360:flags=bicubic,"},
		{"shrunk", 1920, 1080, 0, core.Window{X0: 0.1, X1: 0.9, Y1: 1},
			geom{w: 1920, h: 1080, dw: 640, dh: 450, scale: 640.0 / 1536, cx: 192, cw: 1536, ch: 1080, offX: 192},
			"[b]crop=1536:1080:192:0,scale=640:450:flags=area,"},
		{"tall", 640, 360, 0, core.Window{X0: 0.375, X1: 0.625, Y1: 1},
			geom{w: 640, h: 360, dw: 284, dh: 640, scale: 640.0 / 360, cx: 240, cw: 160, ch: 360, offX: 240},
			"[b]crop=160:360:240:0,scale=284:640:flags=bicubic,"},
		// A 4K camera watched at 640 wide: the crop is in the camera's pixels
		// and the offset and scale in the full frame's.
		{"4K shrunk to 640", 3840, 2160, 640, core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85},
			geom{w: 640, h: 360, dw: 640, dh: 360, scale: 640.0 / 384, cx: 768, cy: 540, cw: 2304, ch: 1296, offX: 128, offY: 90},
			"[a]scale=640:360:flags=area[full];[b]crop=2304:1296:768:540,scale=640:360:flags=area,"},
		{"odd edges, after MaxWidth", 1280, 720, 853, core.Window{X0: 0.333, Y0: 0.333, X1: 0.777, Y1: 0.999},
			geom{w: 852, h: 478, dw: 0, dh: 0},
			""},
	}
	for _, c := range cases {
		o := Options{FPS: 5, MaxWidth: c.maxW, Window: c.win}
		g := o.geometry(c.w, c.h)
		for _, v := range []int{g.cx, g.cy, g.cw, g.ch} {
			if v%2 != 0 {
				t.Errorf("%s: an odd pixel number in %+v", c.name, g)
			}
		}
		if max(g.dw, g.dh) != core.DetSize {
			t.Errorf("%s: the longer side is %d, want %d", c.name, max(g.dw, g.dh), core.DetSize)
		}
		if g.cx+g.cw > c.w || g.cy+g.ch > c.h {
			t.Errorf("%s: the crop leaves the frame: %+v", c.name, g)
		}
		if c.filter == "" {
			continue
		}
		if g != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, g, c.want)
		}
		if got := o.filter(g); !strings.Contains(got, c.filter) || !strings.HasPrefix(got, fmt.Sprintf("[0:v:0]fps=5,split=2[a][b];[a]scale=%d:%d:flags=area[full];", g.w, g.h)) {
			t.Errorf("%s: the filter is %s, want it to hold %s", c.name, got, c.filter)
		}
	}
}

// A rectangle found in the finder picture of a windowed camera lands where the
// camera has it, through the real ffmpeg.
func TestABoxInAWindowedFinderPictureMapsBackToTheFullFrame(t *testing.T) {
	cases := []struct {
		name   string
		size   string
		bx, by int
		bw, bh int
		maxW   int
		full   string // the size of the full frame handed out
		win    core.Window
	}{
		{"enlarged", "640x360", 300, 150, 40, 30, 0, "640x360", core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}},
		{"shrunk", "1920x1080", 900, 500, 200, 120, 0, "1920x1080", core.Window{X0: 0.1, X1: 0.9, Y1: 1}},
		{"odd", "1000x562", 500, 300, 120, 80, 0, "1000x562", core.Window{X0: 0.333, Y0: 0.333, X1: 0.9, Y1: 0.95}},
		{"4K watched at 640", "3840x2160", 1800, 900, 240, 180, 640, "640x360", core.Window{X0: 0.2, Y0: 0.25, X1: 0.8, Y1: 0.85}},
		{"cut from more pixels than handed out, odd", "1280x720", 600, 300, 160, 100, 853, "852x478", core.Window{X0: 0.3, Y0: 0.3, X1: 0.9, Y1: 0.9}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := boxClip(t, "w", c.size, c.bx, c.by, c.bw, c.bh)
			frames, _ := readAll(t, Options{File: path, MaxWidth: c.maxW, Window: c.win})
			f := frames[7]
			if fmt.Sprintf("%dx%d", f.W, f.H) != c.full || len(f.RGB) != f.W*f.H*3 {
				t.Fatalf("the full frame is %dx%d, want all of the picture at %s", f.W, f.H, c.full)
			}
			vw, vh := f.Covered()
			if max(vw, vh) != core.DetSize {
				t.Fatalf("covered %dx%d", vw, vh)
			}
			for y := 0; y < core.DetSize; y++ {
				for x := 0; x < core.DetSize; x++ {
					if o := (y*core.DetSize + x) * 3; (x >= vw || y >= vh) && (f.Det[o] != 114 || f.Det[o+1] != 114 || f.Det[o+2] != 114) {
						t.Fatalf("padding at (%d,%d) is %v", x, y, f.Det[o:o+3])
					}
				}
			}
			x0, y0, x1, y1, ok := bbox(f.Det, core.DetSize, core.DetSize)
			// The grey padding is not above 128, so only the rectangle is seen.
			if !ok {
				t.Fatal("the rectangle is not in the finder picture")
			}
			got := f.InFrame(core.Box{float64(x0) / f.Scale, float64(y0) / f.Scale, float64(x1) / f.Scale, float64(y1) / f.Scale})
			var camW, camH int
			fmt.Sscanf(c.size, "%dx%d", &camW, &camH)
			perX, perY := float64(f.W)/float64(camW), float64(f.H)/float64(camH)
			want := core.Box{float64(c.bx) * perX, float64(c.by) * perY, float64(c.bx+c.bw) * perX, float64(c.by+c.bh) * perY}
			for i := range got {
				if math.Abs(got[i]-want[i]) > 1+0.5/f.Scale {
					t.Fatalf("mapped back to %v, want %v (scale %v)", got, want, f.Scale)
				}
			}
		})
	}
}
