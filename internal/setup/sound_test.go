package setup

import (
	"testing"

	"lifercam/internal/box"
	"lifercam/internal/config"
	"lifercam/internal/listen"
)

type fakeSound struct {
	set    []bool
	models []string
}

func (f *fakeSound) SetOn(on bool)         { f.set = append(f.set, on) }
func (f *fakeSound) SetModel(name string)  { f.models = append(f.models, name) }
func (f *fakeSound) Status() listen.Status { return listen.Status{On: true, LeftOut: 2} }

func TestTheSoundSwitchIsSavedAndAppliedAtOnce(t *testing.T) {
	r := newRig(t)
	ears := &fakeSound{}
	r.s.o.Sound = ears
	if !r.s.Overview().Sound.On {
		t.Fatal("listening is not on by default")
	}
	applies := r.box.applies
	if err := r.s.SetSound(false); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || c.Sound {
		t.Fatalf("saved: %v %v", c, err)
	}
	if len(ears.set) != 1 || ears.set[0] || r.box.applies != applies || r.box.refreshes != 0 {
		t.Errorf("told %v; cameras started again %d times", ears.set, r.box.applies-applies+r.box.refreshes)
	}
	if r.s.Overview().Sound.On {
		t.Error("the page still says on")
	}
	// Another change keeps it off.
	if err := r.s.SetNaming(0.6, 30); err != nil {
		t.Fatal(err)
	}
	if c, _ = config.Load(r.path, false); c.Sound {
		t.Error("another save switched listening on")
	}
}

func TestTheOverviewHasEachCamerasListening(t *testing.T) {
	r := newRig(t)
	r.s.o.Sound = &fakeSound{}
	r.s.mu.Lock()
	r.s.cfg.Cameras = []config.Camera{{Name: "Feeder", URL: "rtsp://cam"}}
	r.s.mu.Unlock()
	r.box.health = []box.Health{{Name: "Feeder", Sound: &listen.Health{State: listen.NoSound, Why: listen.WhyNoSound}}}
	v := r.s.Overview().Sound
	if v.LeftOut != 2 || len(v.Cameras) != 1 || v.Cameras[0].State != "no sound" {
		t.Errorf("%+v", v)
	}
}

func TestTheSoundModelIsSavedAndAppliedAtOnce(t *testing.T) {
	r := newRig(t)
	ears := &fakeSound{}
	r.s.o.Sound = ears
	if got := r.s.Overview().Sound.Model; got != config.SoundPerch {
		t.Fatalf("the model at first is %q", got)
	}
	if err := r.s.SetSoundModel("something"); err == nil {
		t.Error("a word that is no model was saved")
	}
	if err := r.s.SetSoundModel(config.SoundBirdnet3); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || c.SoundModel != config.SoundBirdnet3 {
		t.Fatalf("saved: %v %v", c, err)
	}
	if len(ears.models) != 1 || ears.models[0] != config.SoundBirdnet3 {
		t.Errorf("told %v", ears.models)
	}
}
