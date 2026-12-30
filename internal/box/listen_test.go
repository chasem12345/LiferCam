package box

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/listen"
)

type fakeEar struct {
	url    string
	closed atomic.Bool
}

func (e *fakeEar) Health() listen.Health { return listen.Health{State: listen.Listening, Windows: 7} }
func (e *fakeEar) Close()                { e.closed.Store(true) }

func TestListeningStartsStopsAndRestartsWithTheCamera(t *testing.T) {
	ears := make(chan *fakeEar, 8)
	var hidden string
	h := newHarness(t, func(d *Deps) {
		d.Listen = func(_ context.Context, cam config.Camera, hide func(string) string) Ear {
			e := &fakeEar{url: cam.URL}
			hidden = hide("failed at " + cam.URL)
			ears <- e
			return e
		}
	})
	cam := config.Camera{Name: "feeder", URL: "rtsp://admin:s3cret@10.0.0.9/sub"}
	h.box.Apply([]config.Camera{cam})
	h.next()
	first := <-ears
	if strings.Contains(hidden, "s3cret") || strings.Contains(hidden, "10.0.0.9") {
		t.Errorf("the ear cannot hide the address: %q", hidden)
	}
	got := h.box.Health()[0]
	if got.Sound == nil || got.Sound.State != listen.Listening || got.Sound.Windows != 7 {
		t.Errorf("health %+v", got.Sound)
	}
	if raw, _ := json.Marshal(got); !strings.Contains(string(raw), `"sound":{"state":"listening"`) {
		t.Errorf("status.json would say %s", raw)
	}
	cam.URL = "rtsp://10.0.0.9/other"
	h.box.Apply([]config.Camera{cam})
	h.next()
	second := <-ears
	if !first.closed.Load() || second.closed.Load() || second.url != cam.URL {
		t.Errorf("after a change: first closed %v, second %q closed %v", first.closed.Load(), second.url, second.closed.Load())
	}
	h.box.Apply(nil)
	if !second.closed.Load() {
		t.Error("a removed camera is still listened to")
	}
}

func TestABoxThatDoesNotListenSaysNothingOfSound(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{{Name: "feeder", URL: "rtsp://cam"}})
	h.next()
	if s := h.box.Health()[0].Sound; s != nil {
		t.Errorf("sound %+v", s)
	}
}
