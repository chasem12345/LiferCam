package setup

import "lifercam/internal/config"

// SpeciesInfo is what fetches about the birds: what about.Library is.
type SpeciesInfo interface {
	SetOn(on bool)
}

// SetSpeciesInfo saves whether to fetch a text and photos about a species, and
// stops or starts at once.
func (s *Setup) SetSpeciesInfo(on bool) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.SpeciesInfo = on
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	if s.o.SpeciesInfo != nil {
		s.o.SpeciesInfo.SetOn(on)
	}
	s.o.Log.Info("the setting about the birds was saved", "speciesInfo", on)
	return nil
}
