package box

import (
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/core"
)

func TestNewAreasDoNotStartACameraAgain(t *testing.T) {
	h := newHarness(t, nil)
	h.box.Apply([]config.Camera{feeder})
	src := h.next()
	with := feeder
	with.Areas = config.NewAreas([]core.Area{{Name: "Bath", X1: 1, Y1: 1}})
	h.box.Apply([]config.Camera{with})
	time.Sleep(30 * time.Millisecond)
	if n := h.attempts(); n != 1 || src.closed.Load() {
		t.Errorf("opened %d times, closed %v", n, src.closed.Load())
	}
}
