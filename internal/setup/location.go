package setup

// The exact location, and where the sun is worked out for.

import (
	"lifercam/internal/config"
	"lifercam/internal/web"
)

var _ web.LocationSetup = (*Setup)(nil)

// SetLocation saves the exact location typed on the Settings page; two empty
// boxes clear it. Neither the log nor an error holds it.
func (s *Setup) SetLocation(latitude, longitude string) error {
	l, err := config.ParseLocation(latitude, longitude)
	if err != nil {
		return err
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.Location = l
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("the exact location was saved", "given", l.Latitude != nil)
	return nil
}

// Whereabouts is where the feeder is, as far as the settings say.
func (s *Setup) Whereabouts() web.Whereabouts {
	s.mu.Lock()
	defer s.mu.Unlock()
	return web.Whereabouts{Country: s.cfg.Country, State: s.cfg.State, Latitude: s.cfg.Latitude, Longitude: s.cfg.Longitude}
}
