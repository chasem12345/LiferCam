package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"lifercam/internal/box"
	"lifercam/internal/config"
)

func TestTheLogNamesTheCamerasAndNeverTheirAddresses(t *testing.T) {
	got := cameraNames([]config.Camera{
		{Name: "Feeder", URL: "rtsp://admin:hunter2@10.0.0.9/a"},
		{Name: "Yard", URL: "rtsp://10.0.0.10/b?password=hunter2"},
	})
	if got != "Feeder, Yard" {
		t.Errorf("the log says %q", got)
	}
}

func TestTheCamerasFiguresAreWrittenOnlyWhenTheLogHoldsEverything(t *testing.T) {
	health := []box.Health{{Name: "Feeder", State: box.Watching, Rate: 4.96, Dropped: 3}}
	var level slog.LevelVar
	out := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: &level}))
	logFigures(log, health)
	if out.Len() != 0 {
		t.Errorf("written at the usual amount: %s", out)
	}
	level.Set(config.SlogLevel(config.LogDebug))
	logFigures(log, health)
	if !strings.Contains(out.String(), "picturesPerSecond=5.0") || !strings.Contains(out.String(), "dropped=3") {
		t.Errorf("the figures: %s", out)
	}
}
