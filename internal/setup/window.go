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

// CameraHasLarge says whether a camera has a large stream.
func (s *Setup) CameraHasLarge(name string) bool {
	cam, _ := s.camera(name)
	return cam.LargeURL != ""
}

// Unboxed names the cameras that look at the whole picture without the owner
// having chosen that.
func (s *Setup) Unboxed() []string {
	var out []string
	for _, cam := range s.current().Cameras {
		if len(cam.Boxes()) == 0 && !cam.WholePicture {
			out = append(out, cam.Name)
		}
	}
	return out
}

// KeepWholePicture notes that the owner wants a camera without boxes to stay
// so. A camera that has boxes is left as it is, and none is started again.
func (s *Setup) KeepWholePicture(name string) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		i := indexOf(c.Cameras, name)
		if i < 0 {
			return errors.New("That camera is not in the settings any more.")
		}
		c.Cameras[i].WholePicture = len(c.Cameras[i].Boxes()) == 0
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	return nil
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
