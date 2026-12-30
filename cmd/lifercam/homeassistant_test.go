package main

import (
	"testing"

	"lifercam/internal/box"
	"lifercam/internal/config"
)

func TestHomeAssistantIsToldOfTheCamerasInTheSettings(t *testing.T) {
	got := hassCameras([]config.Camera{{Name: "feeder"}, {Name: "yard"}},
		[]box.Health{{Name: "yard", State: box.Watching}, {Name: "feeder", State: box.NoPicture}, {Name: "gone", State: box.Watching}})
	if len(got) != 2 || got[0].Name != "feeder" || got[0].Watching || got[1].Name != "yard" || !got[1].Watching {
		t.Errorf("%+v", got)
	}
}
