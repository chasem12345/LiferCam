package homeassistant

// The test alert of the Settings page: one Bird visit event of type "test", so
// that the owner can see an automation fire without waiting for a bird. It
// changes no sensor.

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"time"

	"lifercam/internal/stats"
)

// EventTest is the Bird visit event type of a test alert.
const EventTest = "test"

var (
	errTestOff  = errors.New("Home Assistant is turned off, so no test alert was sent. Turn it on and save first.")
	errTestDown = errors.New("LiferCam is not connected to the broker, so no test alert was sent.")
	errTestSend = errors.New("The test alert could not be sent. Try again when the page says Connected.")
)

// testWait is how long a test may wait for the sending goroutine. One older
// than that is dropped: its sender has been told it failed.
const testWait = 2 * sendTime

type testRequest struct {
	until time.Time
	reply chan error // buffered
}

// TestAlert sends one test event on the running link. The error is a plain
// sentence.
func (b *Bridge) TestAlert(ctx context.Context) error {
	b.mu.Lock()
	on, up := b.cfg.On, b.status.Connected
	b.mu.Unlock()
	switch {
	case !on:
		return errTestOff
	case !up:
		return errTestDown
	}
	ctx, cancel := context.WithTimeout(ctx, testWait)
	defer cancel()
	until, _ := ctx.Deadline()
	req := testRequest{until, make(chan error, 1)}
	select {
	case b.tests <- req:
	case <-ctx.Done():
		return errTestSend
	}
	select {
	case err := <-req.reply:
		if err != nil {
			return errTestSend
		}
		return nil
	case <-ctx.Done():
		return errTestSend
	}
}

// testAlert publishes the test event. The picture entity already holds the
// newest bird's picture; when there is none, a drawn one is sent, not retained,
// so that the next real bird's replaces it and nothing of it stays behind.
func (s *session) testAlert() error {
	f, err := stats.LoadFeeder(s.b.o.Store, s.b.o.Now(), s.b.o.Loc)
	if err != nil {
		return err
	}
	m := map[string]any{
		"event_type": EventTest, "species_id": "test", "common_name": "Test bird", "scientific_name": "",
		"camera": "test", "when": s.b.o.Now().In(s.b.o.Loc).Format(time.RFC3339), "seconds": 0, "on_list": false,
		"earlier": [][]any{}, "path": "/",
	}
	have := false
	if f.Newest.Species != "" {
		e, ok, err := s.b.o.Store.EffVisitByID(f.Newest.Run, f.Newest.ID)
		if err != nil {
			return err
		}
		if ok && s.picture(e.BestFile) != nil {
			have = true
			if url := birdOf(e, s.b.o.Names, s.cfg.PageURL, false, s.b.o.Loc).PictureURL; url != "" {
				m["picture_url"] = url
			}
		}
	}
	if !have {
		if err := s.publish(s.t.of(keyPicture), testPicture(), false); err != nil {
			return err
		}
	}
	return s.publish(s.t.of(keyEvent), marshal(m), false)
}

// testPicture draws a plain bird on a plain ground.
func testPicture() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	fill := func(c color.RGBA, cx, cy, rx, ry int) {
		for y := cy - ry; y <= cy+ry; y++ {
			for x := cx - rx; x <= cx+rx; x++ {
				dx, dy := float64(x-cx)/float64(rx), float64(y-cy)/float64(ry)
				if dx*dx+dy*dy <= 1 {
					img.SetRGBA(x, y, c)
				}
			}
		}
	}
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{226, 236, 228, 255}), image.Point{}, draw.Src)
	red, dark := color.RGBA{196, 52, 40, 255}, color.RGBA{40, 30, 28, 255}
	fill(dark, 160, 190, 130, 7)                        // a perch
	fill(red, 150, 135, 75, 48)                         // body
	fill(red, 215, 92, 36, 34)                          // head
	fill(red, 80, 160, 55, 14)                          // tail
	fill(dark, 140, 138, 42, 24)                        // wing
	fill(dark, 228, 84, 6, 6)                           // eye
	fill(color.RGBA{232, 150, 40, 255}, 254, 98, 16, 9) // beak
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil { // to memory
		panic(err)
	}
	return out.Bytes()
}
