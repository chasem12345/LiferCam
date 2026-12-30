package box

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/core"
)

// The live page shows a still picture where a browser cannot play a camera's
// video, and the Settings page draws areas and the window on it. It comes from
// the frames already decoded for the bird finder, so no second connection to
// the camera is made. A frame is only copied while somebody is asking, and only
// turned into a JPEG when asked, at most once a second.
//
// The picture is always the whole one. It is copied from the finder's picture,
// which is already the right size, unless that holds only the camera's window:
// then it is shrunk here from the full frame.

const (
	stillWanted = 10 * time.Second // frames are kept this long after a request
	stillOld    = 5 * time.Second  // an older picture is not shown
	stillEvery  = time.Second      // the least time between two JPEGs
)

type rawStill struct {
	at   time.Time
	w, h int
	bgr  []byte // w*h*3
}

type stills struct {
	wanted atomic.Int64 // copy frames until this moment, in UnixNano
	latest atomic.Pointer[rawStill]

	mu     sync.Mutex // one encoding at a time
	jpeg   []byte
	madeAt time.Time
}

// offer keeps a copy of the frame if a picture has been asked for lately: at
// most DetSize on its longer side.
func (s *stills) offer(f *core.Frame, now time.Time) {
	if now.UnixNano() > s.wanted.Load() {
		return
	}
	if f.ViewW > 0 { // the finder's picture holds only the window
		if r := whole(f); r != nil {
			r.at = now
			s.latest.Store(r)
		}
		return
	}
	w := min(core.DetSize, int(math.Round(float64(f.W)*f.Scale)))
	h := min(core.DetSize, int(math.Round(float64(f.H)*f.Scale)))
	if w <= 0 || h <= 0 || len(f.Det) < core.DetSize*core.DetSize*3 {
		return
	}
	r := &rawStill{at: now, w: w, h: h, bgr: make([]byte, w*h*3)}
	for y := 0; y < h; y++ {
		copy(r.bgr[y*w*3:(y+1)*w*3], f.Det[y*core.DetSize*3:])
	}
	s.latest.Store(r)
}

// whole makes the still of the whole frame from its full picture, sized as the
// finder's picture of a camera with no window is. Each pixel is the mean of the
// frame's pixels under it.
func whole(f *core.Frame) *rawStill {
	if f.W <= 0 || f.H <= 0 || len(f.RGB) < f.W*f.H*3 {
		return nil
	}
	scale := float64(core.DetSize) / float64(max(f.W, f.H))
	w := min(max(int(math.Round(float64(f.W)*scale)), 1), core.DetSize)
	h := min(max(int(math.Round(float64(f.H)*scale)), 1), core.DetSize)
	r := &rawStill{w: w, h: h, bgr: make([]byte, w*h*3)}
	for y := 0; y < h; y++ {
		y0 := y * f.H / h
		y1 := max((y+1)*f.H/h, y0+1)
		for x := 0; x < w; x++ {
			x0 := x * f.W / w
			x1 := max((x+1)*f.W/w, x0+1)
			var red, green, blue int
			for sy := y0; sy < y1; sy++ {
				row := f.RGB[(sy*f.W+x0)*3 : (sy*f.W+x1)*3]
				for i := 0; i < len(row); i += 3 {
					red, green, blue = red+int(row[i]), green+int(row[i+1]), blue+int(row[i+2])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			p := r.bgr[(y*w+x)*3:]
			p[0], p[1], p[2] = byte(blue/n), byte(green/n), byte(red/n)
		}
	}
	return r
}

func (s *stills) encode(r *rawStill, now time.Time) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jpeg != nil && now.Sub(s.madeAt) < stillEvery {
		return s.jpeg
	}
	img := image.NewRGBA(image.Rect(0, 0, r.w, r.h))
	for i, j := 0, 0; i < len(r.bgr); i, j = i+3, j+4 {
		img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = r.bgr[i+2], r.bgr[i+1], r.bgr[i], 255
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		return nil
	}
	s.jpeg, s.madeAt = b.Bytes(), now
	return s.jpeg
}

// Still is the newest watched picture of the camera called name, as a JPEG. The
// first request waits a moment for a frame. ok is false when there is no camera
// of that name or no recent picture from it.
func (b *Box) Still(ctx context.Context, name string) (jpegData []byte, ok bool) {
	b.mu.RLock()
	var c *camera
	for _, cam := range b.order {
		if cam.cfg.Name == name {
			c = cam
		}
	}
	b.mu.RUnlock()
	if c == nil {
		return nil, false
	}
	now := b.d.Now()
	c.still.wanted.Store(now.Add(stillWanted).UnixNano())
	for tries := 0; ; tries++ {
		if r := c.still.latest.Load(); r != nil && b.d.Now().Sub(r.at) < stillOld {
			data := c.still.encode(r, b.d.Now())
			return data, data != nil
		}
		if tries >= 20 {
			return nil, false
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-time.After(75 * time.Millisecond):
		}
	}
}
