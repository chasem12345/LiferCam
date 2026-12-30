package setup

import (
	"slices"
	"testing"

	"lifercam/internal/core"
)

func TestSavingAreasStartsNoCameraAgain(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	applies, refreshes := r.box.applies, r.box.refreshes
	list := []core.Area{{Name: " Feeder ", X0: 0.1, Y0: 0.1, X1: 0.6, Y1: 0.9}}
	if err := r.s.SetAreas("Feeder", list); err != nil {
		t.Fatal(err)
	}
	if r.box.applies != applies || r.box.refreshes != refreshes {
		t.Error("the cameras were touched")
	}
	want := []core.Area{{Name: "Feeder", X0: 0.1, Y0: 0.1, X1: 0.6, Y1: 0.9}}
	if !slices.Equal(r.s.CameraAreas("Feeder"), want) || !slices.Equal(r.saved(t).Cameras[0].Areas.List(), want) {
		t.Errorf("saved as %v", r.saved(t).Cameras[0].Areas)
	}
	if err := r.s.SetAreas("Feeder", []core.Area{{Name: "x", X1: 2, Y1: 1}}); err == nil || !slices.Equal(r.s.CameraAreas("Feeder"), want) {
		t.Error("a bad area was taken")
	}
	if err := r.s.SetAreas("gone", want); err == nil {
		t.Error("areas for no camera")
	}
	if err := r.s.SetAreas("Feeder", nil); err != nil || r.s.CameraAreas("Feeder") != nil {
		t.Error("they cannot all be removed")
	}
}
