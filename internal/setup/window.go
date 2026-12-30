package setup

// A camera's windows: the parts of its picture birds are looked for in.

import (
	"errors"

	"lifercam/internal/config"
	"lifercam/internal/core"
)

// CameraWindows is all of a camera's windows, none for the whole picture.
func (s *Setup) CameraWindows(name string) []core.Window {
	cam, _ := s.camera(name)
	return cam.Boxes()
}

// SetWindows saves a camera's windows, in place of all it had, and starts that
// camera again when they changed.
func (s *Setup) SetWindows(name string, list []core.Window) error {
	list, err := config.CheckWindows(list)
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
		return c.Cameras[i].SetBoxes(list)
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a camera's windows were saved", "camera", name, "boxes", len(list))
	s.o.Box.Apply(s.Cameras())
	return nil
}
