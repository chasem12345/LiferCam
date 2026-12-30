package box

import (
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestTheStillIsTheWholePictureWhenTheCameraHasAWindow(t *testing.T) {
	cases := []struct {
		name         string
		w, h         int
		wantW, wantH int
	}{
		{"the size of the finder", 640, 360, 640, 360},
		{"larger", 1920, 1080, 640, 360},
		{"smaller", 320, 180, 640, 360},
		{"tall", 360, 640, 360, 640},
	}
	for _, c := range cases {
		// The camera's left half is red and its right half blue; the finder's
		// picture, which holds a window, is all green.
		f := &core.Frame{W: c.w, H: c.h, RGB: make([]byte, c.w*c.h*3), Det: make([]byte, core.DetSize*core.DetSize*3),
			Scale: 2, OffX: 10, OffY: 10, ViewW: 640, ViewH: 360}
		for y := 0; y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				if x < c.w/2 {
					f.RGB[(y*c.w+x)*3] = 200
				} else {
					f.RGB[(y*c.w+x)*3+2] = 100
				}
			}
		}
		for i := 1; i < len(f.Det); i += 3 {
			f.Det[i] = 255
		}
		var s stills
		now := time.Unix(1000, 0)
		s.wanted.Store(now.Add(time.Minute).UnixNano())
		s.offer(f, now)
		r := s.latest.Load()
		if r == nil || r.w != c.wantW || r.h != c.wantH {
			t.Fatalf("%s: the still is %+v", c.name, r)
		}
		left, right := r.bgr[:3], r.bgr[(r.w-1)*3:r.w*3]
		if left[0] != 0 || left[1] != 0 || left[2] != 200 || right[0] != 100 || right[1] != 0 || right[2] != 0 {
			t.Fatalf("%s: left %v right %v, want red and blue in blue, green, red", c.name, left, right)
		}
	}
}
