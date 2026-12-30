package web

import (
	"strings"
	"testing"

	"lifercam/internal/store"
)

func TestALiveRunIsShownByItsCamerasNamesOnly(t *testing.T) {
	old := store.Run{Mode: "live", Source: "feeder (rtsp://admin:***@192.168.1.20:554/sub, pictures from rtsp://admin:***@192.168.1.20:554/main), yard (rtsp://viewer:***@cam2.lan/1)"}
	if got := runSource(old); got != "feeder, yard" || strings.Contains(got, "rtsp") {
		t.Errorf("an older live run is shown as %q", got)
	}
	if got := runSource(store.Run{Mode: "live", Source: "feeder, yard"}); got != "feeder, yard" {
		t.Errorf("a live run is shown as %q", got)
	}
	replay := store.Run{Mode: "replay", Source: "feeder: 3 recordings, first a (1).mkv"}
	if got := runSource(replay); got != replay.Source {
		t.Errorf("a replay is shown as %q", got)
	}
}
