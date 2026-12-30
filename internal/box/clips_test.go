package box

import (
	"context"
	"sync"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/core"
)

type happenings struct {
	mu    sync.Mutex
	did   []string
	given []string
}

func (o *happenings) add(s string) { o.mu.Lock(); defer o.mu.Unlock(); o.did = append(o.did, s) }

type orderedClips struct{ o *happenings }

func (c orderedClips) Visit(v core.Visit) {
	c.o.mu.Lock()
	defer c.o.mu.Unlock()
	c.o.given = append(c.o.given, v.ID)
}
func (c orderedClips) Close() { c.o.add("clips closed") }

type orderedLarge struct{ o *happenings }

func (orderedLarge) Watch(*core.Frame)                        {}
func (orderedLarge) Improve(context.Context, *core.Track) int { return 0 }
func (l orderedLarge) Close()                                 { l.o.add("large closed") }

func TestClosedVisitsGoToTheClipsWhichCloseBeforeTheLargeStream(t *testing.T) {
	o := &happenings{}
	h := newHarness(t, func(d *Deps) {
		d.OpenLarge = func(context.Context, config.Camera) (Large, error) { return orderedLarge{o}, nil }
		d.Clips = func(config.Camera, Large) Clips { return orderedClips{o} }
	})
	h.box.Apply([]config.Camera{{Name: "feeder", URL: "rtsp://h/s", LargeURL: "rtsp://h/l"}})
	h.sighting(h.next())
	eventually(t, "the bird is saved", func() bool { return h.sink.trackCount() == 1 })
	o.mu.Lock()
	early := len(o.given)
	o.mu.Unlock()
	if early != 0 {
		t.Fatal("a visit that is still open was given to the clips")
	}
	h.box.Close() // closes the visit
	if len(o.given) != 1 || o.given[0] != h.sink.closedV[0] {
		t.Errorf("given %v, closed %v", o.given, h.sink.closedV)
	}
	if len(o.did) != 2 || o.did[0] != "clips closed" || o.did[1] != "large closed" {
		t.Errorf("order %v", o.did)
	}
}
