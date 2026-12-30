package box

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/core"
)

// stillFrame is a 320x180 camera frame as capture hands it out: the finder's
// picture is 640x640 in blue, green, red, filled to 640x360.
func stillFrame() *core.Frame {
	f := &core.Frame{Camera: "feeder", W: fw, H: fh, Scale: 2, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3)}
	for i := 0; i < 360*core.DetSize; i++ {
		f.Det[i*3+2] = 255 // red
	}
	return f
}

func TestTheStillPictureIsTheNewestFrameAndOnlyKeptWhenAsked(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{{Name: "feeder", URL: "rtsp://127.0.0.1/x"}})
	src := h.next()
	src.ch <- stillFrame()
	src.ch <- stillFrame()
	h.box.mu.RLock()
	c := h.box.order[0]
	h.box.mu.RUnlock()
	if c.still.latest.Load() != nil {
		t.Fatal("a frame was copied although nobody had asked for a picture")
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case src.ch <- stillFrame():
				time.Sleep(10 * time.Millisecond)
			case <-stop:
				return
			}
		}
	}()
	data, ok := h.box.Still(context.Background(), "feeder")
	close(stop)
	<-done
	if !ok {
		t.Fatal("no picture")
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 640 || b.Dy() != 360 {
		t.Fatalf("the picture is %v, want 640x360 without the finder's padding", b)
	}
	if r, g, bl, _ := img.At(320, 180).RGBA(); r>>8 < 200 || g>>8 > 60 || bl>>8 > 60 {
		t.Fatalf("the picture should be red, got %d %d %d", r>>8, g>>8, bl>>8)
	}
	again, _ := h.box.Still(context.Background(), "feeder")
	if &again[0] != &data[0] {
		t.Error("a second JPEG was made within a second")
	}
	if _, ok := h.box.Still(context.Background(), "nobody"); ok {
		t.Error("a camera that is not there gave a picture")
	}
}
