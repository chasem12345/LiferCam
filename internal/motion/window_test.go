package motion

import (
	"testing"

	"lifercam/internal/core"
)

// A frame of 640x360 whose finder picture holds the window from (128, 90),
// 384x216, enlarged to 640x360.
func windowed(det []byte) *core.Frame {
	return &core.Frame{W: 640, H: 360, Det: det, Scale: 640.0 / 384, OffX: 128, OffY: 90, ViewW: 640, ViewH: 360}
}

func TestMotionInAWindowIsReportedWhereItIsInTheFrame(t *testing.T) {
	s := scene{vw: 640, vh: 360}
	d := New(Options{PadPx: 1})
	for i := 0; i < 8; i++ {
		if r := d.UpdateFrame(windowed(s.picture(0))); !r.Warmup {
			t.Fatalf("frame %d: %+v", i, r)
		}
	}
	p := s.picture(0)
	square(p, 320, 200, 40, 250)
	r := d.UpdateFrame(windowed(p))
	if len(r.Regions) != 1 {
		t.Fatalf("regions %v", r.Regions)
	}
	// Finder 320..360 by 200..240, divided by the scale and moved by the offset.
	want := core.Box{320, 210, 344, 234}
	for i, v := range r.Regions[0] {
		if v < want[i]-4 || v > want[i]+4 {
			t.Fatalf("region %v, want about %v", r.Regions[0], want)
		}
	}
}

func TestMotionStartsOverWhenTheWindowMoves(t *testing.T) {
	s := scene{vw: 640, vh: 360}
	d := New(Options{})
	for i := 0; i < 10; i++ {
		d.UpdateFrame(windowed(s.picture(0)))
	}
	f := windowed(s.picture(0))
	f.OffX = 0
	if r := d.UpdateFrame(f); !r.Warmup {
		t.Fatalf("a moved window was compared with the old background: %+v", r)
	}
}
