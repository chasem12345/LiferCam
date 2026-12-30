package main

import (
	"log/slog"
	"path/filepath"
	"testing"

	"lifercam/internal/config"
)

func TestAReplayRunAsksNobodyAboutBirds(t *testing.T) {
	cfg := &config.Config{Data: t.TempDir(), SpeciesInfo: true}
	replay := newAbout(cfg, true, slog.Default())
	defer replay.Close()
	if replay.Fetching() || replay.Want("avibase-1", "Aus primus", "A bird") {
		t.Error("a replay would fetch")
	}
	// A live run and -serve-only go by the setting.
	live := newAbout(cfg, false, slog.Default())
	defer live.Close()
	if !live.Fetching() {
		t.Error("the setting is on")
	}
}

func TestNoPlaceMeansNoMonthsChart(t *testing.T) {
	months := regionMonths(filepath.Join(t.TempDir(), "places.pack"), (*where)(nil).Chosen, slog.Default())
	if _, ok := months("avibase-1"); ok {
		t.Error("a chart with no place")
	}
}
