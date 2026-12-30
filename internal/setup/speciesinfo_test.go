package setup

import (
	"testing"

	"lifercam/internal/config"
)

type fakeAbout struct{ set []bool }

func (f *fakeAbout) SetOn(on bool) { f.set = append(f.set, on) }

func TestTheSwitchAboutTheBirdsIsSavedAndAppliedAtOnce(t *testing.T) {
	r := newRig(t)
	info := &fakeAbout{}
	r.s.o.SpeciesInfo = info
	if !r.s.Overview().SpeciesInfo {
		t.Fatal("not on by default")
	}
	if err := r.s.SetSpeciesInfo(false); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || c.SpeciesInfo {
		t.Fatalf("saved: %v %v", c, err)
	}
	if len(info.set) != 1 || info.set[0] || r.s.Overview().SpeciesInfo {
		t.Errorf("told %v", info.set)
	}
	// Another change keeps it off.
	if err := r.s.SetNaming(0.6, 30); err != nil {
		t.Fatal(err)
	}
	if c, _ = config.Load(r.path, false); c.SpeciesInfo {
		t.Error("another save switched it on")
	}
}
