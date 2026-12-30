package core

// Window is the part of a camera's picture that birds are looked for in. Its
// sides are fractions of the picture, as an Area's are: 0 at the left and top
// and 1 at the right and bottom. The zero Window is the whole picture.
type Window struct {
	X0 float64 `json:"x0"`
	Y0 float64 `json:"y0"`
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	// FromLarge cuts the window from the camera's large stream when it has one,
	// so that the finder sees real detail in place of enlarged pixels. It costs
	// the decoding of that stream. It means nothing for the whole picture.
	FromLarge bool `json:"fromLarge,omitempty"`
}

// MaxWindows is how many windows one camera may have. Each is a run of the bird
// finder, so there has to be an end to them.
const MaxWindows = 4

// Whole says that the window is the whole picture.
func (w Window) Whole() bool {
	return w.X0 == 0 && w.Y0 == 0 && (w.X1 == 0 && w.Y1 == 0 || w.X1 == 1 && w.Y1 == 1)
}
