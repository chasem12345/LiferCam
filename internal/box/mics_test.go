package box

import (
	"context"
	"strings"
	"testing"

	"lifercam/internal/config"
)

func TestACameraThatIsNotListenedToOpensNoEar(t *testing.T) {
	ears := make(chan *fakeEar, 8)
	h := newHarness(t, func(d *Deps) {
		d.Listen = func(_ context.Context, cam config.Camera, _ func(string) string) Ear {
			e := &fakeEar{url: cam.URL}
			ears <- e
			return e
		}
	})
	cam := config.Camera{Name: "feeder", URL: "rtsp://cam", Deaf: true}
	h.box.Apply([]config.Camera{cam})
	h.next()
	if len(ears) != 0 || h.box.Health()[0].Sound != nil {
		t.Fatal("a camera that is not listened to has an ear")
	}
	cam.Deaf = false
	h.box.Apply([]config.Camera{cam})
	h.next()
	first := <-ears
	cam.Deaf = true
	h.box.Apply([]config.Camera{cam})
	h.next()
	if !first.closed.Load() || len(ears) != 0 {
		t.Error("the ear was not closed, or another was opened")
	}
}

func TestMicEarsAreOpenedChangedAndClosed(t *testing.T) {
	var opened []*fakeEar
	var hidden []string
	h := newHarness(t, func(d *Deps) {
		d.ListenMic = func(_ context.Context, mic config.Mic, hide func(string) string) Ear {
			e := &fakeEar{url: mic.URL}
			opened = append(opened, e)
			hidden = append(hidden, hide("cannot open "+mic.URL))
			return e
		}
	})
	yard := config.Mic{Name: "yard", URL: "rtsp://admin:s3cret@10.0.0.9/a"}
	usb := config.Mic{Name: "porch", URL: "alsa:plughw:CARD=Device,DEV=0"}
	off := config.Mic{Name: "shed", URL: "rtsp://other", Deaf: true}
	h.box.ApplyMics([]config.Mic{yard, usb, off})
	if len(opened) != 2 || len(h.box.MicHealth()) != 2 {
		t.Fatalf("%d ears", len(opened))
	}
	if strings.Contains(hidden[0], "s3cret") || strings.Contains(hidden[0], "10.0.0.9") || !strings.Contains(hidden[1], "plughw") {
		t.Errorf("hidden: %q", hidden)
	}
	h.box.ApplyMics([]config.Mic{yard, usb, off})
	if len(opened) != 2 {
		t.Error("the same list opened ears again")
	}
	yard.URL = "rtsp://10.0.0.9/b"
	h.box.ApplyMics([]config.Mic{yard, usb})
	if len(opened) != 3 || !opened[0].closed.Load() || opened[1].closed.Load() {
		t.Error("a changed microphone was not closed and opened again")
	}
	usb.Deaf = true
	h.box.ApplyMics([]config.Mic{yard, usb})
	if !opened[1].closed.Load() || len(h.box.MicHealth()) != 1 {
		t.Error("a microphone switched off is still listened to")
	}
	h.box.Close()
	if !opened[2].closed.Load() {
		t.Error("closing the box left a microphone open")
	}
}
