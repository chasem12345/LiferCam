package setup

// The named areas of a camera's picture.

import (
	"errors"

	"lifercam/internal/config"
	"lifercam/internal/core"
)

// CameraAreas is a camera's named areas, nil when it has none. A camera that
// is running asks as each bird is named.
func (s *Setup) CameraAreas(name string) []core.Area {
	cam, _ := s.camera(name)
	return cam.Areas.List()
}

// SetAreas saves a camera's areas. They apply to birds named from now on; the
// camera is not started again.
func (s *Setup) SetAreas(name string, list []core.Area) error {
	list, err := config.CheckAreas(list)
	if err != nil {
		return err
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		i := indexOf(c.Cameras, name)
		if i < 0 {
			return errors.New("That camera is not in the settings any more.")
		}
		c.Cameras[i].Areas = config.NewAreas(list)
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a camera's areas were saved", "camera", name, "areas", len(list))
	return nil
}
