package setup

// The Sound page: which sources there are, listening to one, and its filter. A
// source's address stays here and in the listening; the page is given names
// only.

import (
	"context"
	"errors"
	"io"

	"lifercam/internal/config"
	"lifercam/internal/listen"
	"lifercam/internal/web"
)

var _ web.SoundDesk = (*Setup)(nil)

// soundFilters are the sources' filters by name.
func soundFilters(c *config.Config) map[string]config.SoundFilter {
	out := map[string]config.SoundFilter{}
	for _, cam := range c.Cameras {
		out[cam.Name] = cam.Filter
	}
	for _, m := range c.Mics {
		out[m.Name] = m.Filter
	}
	return out
}

// SoundSources are the cameras and microphones, with how listening to each is
// going. A copy that does not listen has none.
func (s *Setup) SoundSources() []web.SoundSource {
	if s.o.Sound == nil {
		return nil
	}
	cams, mics := s.Cameras(), s.Mics()
	health := map[string]listen.Health{}
	for _, h := range s.o.Box.Health() {
		if h.Sound != nil {
			health[h.Name] = *h.Sound
		}
	}
	for _, h := range s.o.Box.MicHealth() {
		health[h.Name] = h.Sound
	}
	source := func(name string, mic, listens bool, f config.SoundFilter) web.SoundSource {
		v := web.SoundSource{Name: name, Mic: mic, Filter: f}
		switch h, ok := health[name]; {
		case !listens:
			v.State = "switched off"
		case !ok:
			v.State = "not listening"
		default:
			v.State, v.Why = h.State, h.Why
		}
		return v
	}
	var out []web.SoundSource
	for _, c := range cams {
		out = append(out, source(c.Name, false, c.Listens(), c.Filter))
	}
	for _, m := range mics {
		out = append(out, source(m.Name, true, m.Listens(), m.Filter))
	}
	return out
}

// SoundWatch starts listening to one source for the page.
func (s *Setup) SoundWatch(ctx context.Context, name string) (io.ReadCloser, error) {
	if s.o.Sound == nil {
		return nil, web.ErrNoSource
	}
	var cam listen.Camera
	for _, c := range s.Cameras() {
		if c.Name == name {
			cam = listen.Camera{Name: c.Name, URL: c.URL, Transport: c.Transport}
		}
	}
	for _, m := range s.Mics() {
		if m.Name == name {
			cam = listen.Camera{Name: m.Name, URL: m.URL, Transport: m.Transport, Mic: true}
		}
	}
	if cam.Name == "" {
		return nil, web.ErrNoSource
	}
	r, err := s.o.Sound.Watch(ctx, cam)
	if errors.Is(err, listen.ErrViewers) {
		return nil, web.ErrManyListeners
	}
	return r, err
}

// SoundHeard is what was heard on a source lately.
func (s *Setup) SoundHeard(name string) []web.HeardNow {
	if s.o.Sound == nil {
		return nil
	}
	var out []web.HeardNow
	for _, r := range s.o.Sound.Recent(name) {
		out = append(out, web.HeardNow{Species: r.ID, Start: r.Start, End: r.End, P: r.P})
	}
	return out
}

// SetSoundFilter saves one source's filter; the listening goes by it at once,
// and no camera is started again.
func (s *Setup) SetSoundFilter(name string, f config.SoundFilter) error {
	if err := f.Check(); err != nil {
		return errors.New("That is not a choice LiferCam knows.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		if i := indexOf(c.Cameras, name); i >= 0 {
			c.Cameras[i].Filter = f
			return nil
		}
		if i := indexOfMic(c.Mics, name); i >= 0 {
			c.Mics[i].Filter = f
			return nil
		}
		return errors.New("That camera or microphone is not in the settings any more.")
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a sound filter was saved", "source", name, "highpassHz", f.HighpassHz, "lowpassHz", f.LowpassHz, "denoise", f.Denoise)
	return nil
}
