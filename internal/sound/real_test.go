package sound

import (
	"context"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
)

// realModel loads the models of LIFERCAM_SOUND_MODELS, or skips.
func realModel(t *testing.T) *Model {
	t.Helper()
	dir := os.Getenv("LIFERCAM_SOUND_MODELS")
	if dir == "" {
		t.Skip("LIFERCAM_SOUND_MODELS is not set")
	}
	m, err := Load(dir, Options{Threads: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func TestRealModelsLoadWithTheStatedNamesShapesAndWidth(t *testing.T) {
	m := realModel(t)
	if !slices.Equal(m.backbone.Inputs, []string{"inputs"}) ||
		!slices.Equal(m.backbone.Outputs, []string{"embedding", "spatial_embedding"}) ||
		!slices.Equal(m.head.Inputs, []string{"spatial_embedding"}) ||
		!slices.Equal(m.head.Outputs, []string{"label"}) {
		t.Fatalf("names %v %v %v %v", m.backbone.Inputs, m.backbone.Outputs, m.head.Inputs, m.head.Outputs)
	}
	spatial, err := m.backbone.OutputShape("spatial_embedding")
	if err != nil || len(spatial) != 4 || !slices.Equal(spatial[1:], []int64{16, 4, 1536}) {
		t.Fatalf("spatial_embedding %v %v", spatial, err)
	}
	head, err := m.head.OutputShape("label")
	if err != nil || len(head) != 2 || head[1] != 10298 || m.Labels.Labels() != 10298 {
		t.Fatalf("head %v %v, %d labels", head, err, m.Labels.Labels())
	}
	if _, err := m.head.OutputShape("nope"); err == nil {
		t.Error("an unknown output has a shape")
	}
	if _, _, err := m.backbone.RunNamed(context.Background(), make([]float32, Window), []int64{1, Window}, "nope", nil); err == nil {
		t.Error("an unknown output was run")
	}
}

func TestRealModelGivesTheSameWindowTheSameScoresTwice(t *testing.T) {
	m := realModel(t)
	r := rand.New(rand.NewPCG(3, 4))
	noise := make([]float32, Window)
	for i := range noise {
		noise[i] = float32(r.NormFloat64() * 0.01)
	}
	before := slices.Clone(noise)
	a, err := m.Window(context.Background(), noise)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Window(context.Background(), noise)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(noise, before) {
		t.Error("the window was changed")
	}
	if len(a) != m.Labels.Species() || len(a) != len(b) {
		t.Fatalf("%d and %d scores for %d species", len(a), len(b), m.Labels.Species())
	}
	for i := range a {
		if a[i].ID != b[i].ID || math.Abs(a[i].P-b[i].P) > 1e-9 || !(a[i].P >= 0 && a[i].P <= 1) {
			t.Fatalf("species %s: %v then %v", a[i].ID, a[i].P, b[i].P)
		}
	}
	t.Logf("white noise, top: %v", Top(a, 3))
}

func TestRealModelOnSilence(t *testing.T) {
	m := realModel(t)
	got, err := m.Window(context.Background(), make([]float32, Window))
	if err != nil {
		t.Fatal(err)
	}
	top := Top(got, 3)
	t.Logf("silence, top: %v", top)
	if top[0].P >= DefaultFloor {
		t.Errorf("silence is heard as %s at %.3f", top[0].ID, top[0].P)
	}
}
