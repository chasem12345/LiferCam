package setup

import (
	"context"
	"io"
	"strings"
	"testing"

	"lifercam/internal/box"
	"lifercam/internal/config"
	"lifercam/internal/listen"
	"lifercam/internal/sound"
	"lifercam/internal/web"
)

type fakeSound struct {
	set      []bool
	models   []string
	filters  map[string]config.SoundFilter
	recent   []sound.Run
	watched  []listen.Camera
	watchErr error
}

func (f *fakeSound) SetOn(on bool)                              { f.set = append(f.set, on) }
func (f *fakeSound) SetModel(name string)                       { f.models = append(f.models, name) }
func (f *fakeSound) SetFilters(m map[string]config.SoundFilter) { f.filters = m }
func (f *fakeSound) Recent(string) []sound.Run                  { return f.recent }
func (f *fakeSound) Watch(_ context.Context, cam listen.Camera) (io.ReadCloser, error) {
	f.watched = append(f.watched, cam)
	return io.NopCloser(strings.NewReader("")), f.watchErr
}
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

func TestASourcesSoundFilterIsSavedAndAppliedWithoutStartingAnything(t *testing.T) {
	r := newRig(t)
	ears := &fakeSound{}
	r.s.o.Sound = ears
	r.add(t, input())
	if err := r.s.SaveMic(web.MicInput{Name: "yard", Kind: web.MicNetwork, Address: "rtsp://10.0.0.7/yard", Listen: true}); err != nil {
		t.Fatal(err)
	}
	applies := r.box.applies
	want := config.SoundFilter{HighpassHz: 300, Denoise: 1}
	for _, name := range []string{"Feeder", "yard"} {
		if err := r.s.SetSoundFilter(name, want); err != nil {
			t.Fatal(err)
		}
		if ears.filters[name] != want {
			t.Fatalf("%s: the listening was told %+v", name, ears.filters)
		}
	}
	c := r.saved(t)
	if c.Cameras[0].Filter != want || c.Mics[0].Filter != want || r.box.applies != applies {
		t.Fatalf("%+v %+v, %d applies", c.Cameras[0].Filter, c.Mics[0].Filter, r.box.applies-applies)
	}
	sources := r.s.SoundSources()
	if len(sources) != 2 || sources[0].Filter != want || !sources[1].Mic {
		t.Fatalf("%+v", sources)
	}
	// Changing a camera on its page keeps its filter.
	f, err := r.s.Form("Feeder", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.s.SetCameraListen(f.Original, false); err != nil {
		t.Fatal(err)
	}
	if r.saved(t).Cameras[0].Filter != want {
		t.Fatal("the filter was lost")
	}
	stream, err := r.s.SoundWatch(context.Background(), "Feeder")
	if err != nil {
		t.Fatal(err)
	}
	stream.Close()
	if len(ears.watched) != 1 || ears.watched[0].URL != r.saved(t).Cameras[0].URL {
		t.Fatal("watched something else")
	}
	ears.watchErr = listen.ErrViewers
	if _, err := r.s.SoundWatch(context.Background(), "Feeder"); err != web.ErrManyListeners {
		t.Fatal(err)
	}
	if _, err := r.s.SoundWatch(context.Background(), "nobody"); err != web.ErrNoSource {
		t.Fatal(err)
	}
	if err := r.s.SetSoundFilter("nobody", want); err == nil {
		t.Fatal("saved for nobody")
	}
}
