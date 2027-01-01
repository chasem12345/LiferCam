package box

// Microphones of their own. One has no picture, so all the box does is open
// its ear and close it; the ear opens the sound again by itself when it stops.

import (
	"slices"

	"lifercam/internal/config"
	"lifercam/internal/listen"
)

type micEar struct {
	cfg config.Mic
	ear Ear
}

// MicHealth is how listening to one microphone is going.
type MicHealth struct {
	Name  string
	Sound listen.Health
}

// ApplyMics makes the microphones listened to those in mics that are to be
// listened to: as Apply does for cameras, only the ones that differ are
// closed or opened. Every ear that goes has ended before a new one opens, so
// that a sound device is free again.
func (b *Box) ApplyMics(mics []config.Mic) {
	b.applyMu.Lock()
	defer b.applyMu.Unlock()
	b.mu.RLock()
	closed, running := b.closed, slices.Clone(b.mics)
	b.mu.RUnlock()
	if closed || b.d.ListenMic == nil {
		return
	}
	var wanted []config.Mic
	seen := map[string]bool{}
	for _, m := range mics {
		if m.Listens() && m.Name != "" && !seen[m.Name] {
			seen[m.Name] = true
			wanted = append(wanted, m)
		}
	}
	// A change of the sound filter alone is applied by the listening, live.
	key := func(m config.Mic) config.Mic { m.Filter = config.SoundFilter{}; return m }
	kept := map[config.Mic]*micEar{}
	for _, m := range running {
		if slices.ContainsFunc(wanted, func(w config.Mic) bool { return key(w) == key(m.cfg) }) {
			kept[key(m.cfg)] = m
			continue
		}
		m.ear.Close()
		b.d.Log.Info("a microphone is no longer listened to", "microphone", m.cfg.Name)
	}
	var next []*micEar
	for _, cfg := range wanted {
		if m := kept[key(cfg)]; m != nil {
			next = append(next, m)
			continue
		}
		hide := func(text string) string {
			if _, usb := cfg.Device(); usb {
				return scrubbed(text) // a device's name is no secret
			}
			return scrubbed(text, cfg.URL)
		}
		if ear := b.d.ListenMic(b.ctx, cfg, hide); ear != nil {
			next = append(next, &micEar{cfg, ear})
			b.d.Log.Info("a microphone is listened to", "microphone", cfg.Name)
		}
	}
	b.mu.Lock()
	b.mics = next
	b.mu.Unlock()
}

// MicHealth says how listening to each microphone is going.
func (b *Box) MicHealth() []MicHealth {
	b.mu.RLock()
	mics := slices.Clone(b.mics)
	b.mu.RUnlock()
	out := make([]MicHealth, 0, len(mics))
	for _, m := range mics {
		out = append(out, MicHealth{Name: m.cfg.Name, Sound: m.ear.Health()})
	}
	return out
}
