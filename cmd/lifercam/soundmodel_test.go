package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/sound"
	"lifercam/internal/store"
)

func TestPerchIsTheSoundModelUnlessTheSettingSaysOtherwise(t *testing.T) {
	c, err := config.Load(filepath.Join(t.TempDir(), "none.json"), true)
	if err != nil || c.SoundModel != config.SoundPerch {
		t.Fatal(c, err)
	}
	s := soundSpec(c.SoundModel, "m", "v2026", false, slog.Default())
	if s.Name != "perch" || s.Dir != filepath.Join("m", "sound") || s.Files != nil || s.Shape != (sound.Shape{}) {
		t.Errorf("perch: %+v", s)
	}
	s = soundSpec(config.SoundBirdnet3, "m", "v2026", false, slog.Default())
	if s.Name != "birdnet3" || s.Dir != filepath.Join("m", "sound-birdnet3") || len(s.Files) != 2 || s.Shape != sound.V3Shape {
		t.Errorf("the other: %+v", s)
	}
}

func TestARunIsStoredWithTheWindowsItsModelCounted(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	start := time.Now().Truncate(time.Millisecond)
	if err := st.BeginRun(store.Run{ID: "r", Started: start, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	// Three windows of 3 s, 1.5 s apart.
	run := sound.Run{ID: "wren", To: 6 * time.Second, Start: start, End: start.Add(6 * time.Second), P: 0.9, Windows: 3, Held: true}
	if err := saveHeard(st, "r")("feeder", []sound.Run{run}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.HeardByID(1)
	if err != nil || !ok || got.Windows != 3 || !got.Held || got.End.Sub(got.Start) != 6*time.Second {
		t.Fatal(got, ok, err)
	}
}

// The real second model, loaded as the live program loads it, when
// LIFERCAM_SOUND_V3 names its folder.
func TestTheSecondModelLoadsAsTheLiveProgramLoadsIt(t *testing.T) {
	dir := os.Getenv("LIFERCAM_SOUND_V3")
	if dir == "" {
		t.Skip("set LIFERCAM_SOUND_V3 to the second model's folder")
	}
	models := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(models, "sound-birdnet3")); err != nil {
		t.Fatal(err)
	}
	labels, err := sound.ReadLabelMap(filepath.Join(dir, sound.V3LabelFile))
	if err != nil {
		t.Fatal(err)
	}
	s := soundSpec(config.SoundBirdnet3, models, labels.Edition, false, slog.Default())
	m, err := s.Load(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if sound.ShapeOf(m) != s.Shape {
		t.Errorf("the model wants %+v, the listener cuts %+v", sound.ShapeOf(m), s.Shape)
	}
	if _, err := m.Window(t.Context(), make([]float32, s.Shape.Window)); err != nil {
		t.Error(err)
	}
}
