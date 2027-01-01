package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"lifercam/internal/core"
)

// A camera's windows: the parts of its picture birds are looked for in, kept
// with the camera in the settings file. Unlike its areas, a change of them
// starts the camera again (SameStreams), since it changes what ffmpeg is asked
// for.
//
// One window is kept under "window", as it was when a camera could have only
// one, so such a file stays as it was and an older copy of the program still
// reads it. Two or more are kept under "windows".

// minWindowSide is the smallest width and height of a window, as a share of the
// picture's.
const minWindowSide = 0.25

// CheckWindow says in plain words what is wrong with a window. A window that is
// the whole picture comes back as the zero value.
func CheckWindow(w core.Window) (core.Window, error) {
	if w.Whole() {
		return core.Window{}, nil
	}
	for _, v := range []float64{w.X0, w.Y0, w.X1, w.Y1} {
		// Written this way round, "not a number" is refused too.
		if !(v >= 0 && v <= 1) || math.IsInf(v, 0) {
			return core.Window{}, errors.New("The box reaches outside the picture.")
		}
	}
	if !(w.X0 < w.X1 && w.Y0 < w.Y1) {
		return core.Window{}, errors.New("The box's left side must be left of its right side, and its top above its bottom.")
	}
	// A hair of room for the rounding of fractions: 0.6 - 0.35 is just under 0.25.
	const least = minWindowSide - 1e-9
	if w.X1-w.X0 < least || w.Y1-w.Y0 < least {
		return core.Window{}, errors.New("The box is too small. It must be at least a quarter of the picture's width and a quarter of its height.")
	}
	return w, nil
}

// Windows is a list of two or more windows. Like Areas it is held as text so
// that Camera can still be compared with ==, and is written in the file as an
// ordinary list.
type Windows string

func newWindows(list []core.Window) Windows {
	if len(list) == 0 {
		return ""
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return "" // only a number that is not one, which CheckWindow refuses
	}
	return Windows(raw)
}

// List is the windows, nil when there are none.
func (w Windows) List() []core.Window {
	var out []core.Window
	if w != "" {
		json.Unmarshal([]byte(w), &out) //nolint:errcheck // made by newWindows
	}
	return out
}

// MarshalJSON writes the list.
func (w Windows) MarshalJSON() ([]byte, error) {
	if w == "" {
		return []byte("[]"), nil
	}
	return []byte(w), nil
}

// UnmarshalJSON reads the list.
func (w *Windows) UnmarshalJSON(raw []byte) error {
	var list []core.Window
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	*w = newWindows(list)
	return nil
}

// CheckWindows says in plain words what is wrong with a camera's list of
// windows. A list of one that is the whole picture comes back empty.
func CheckWindows(list []core.Window) ([]core.Window, error) {
	if len(list) > core.MaxWindows {
		return nil, fmt.Errorf("A camera can have at most %d boxes.", core.MaxWindows)
	}
	var out []core.Window
	for _, w := range list {
		w, err := CheckWindow(w)
		if err != nil {
			return nil, err
		}
		if !w.Whole() {
			out = append(out, w)
		} else if len(list) > 1 {
			return nil, errors.New("A box that is the whole picture must be the only one.")
		}
	}
	return out, nil
}

// Boxes is the camera's windows, none for the whole picture.
func (c Camera) Boxes() []core.Window {
	if c.Windows != "" {
		return c.Windows.List()
	}
	if c.Window.Whole() {
		return nil
	}
	return []core.Window{c.Window}
}

// SetBoxes checks the list and makes it the camera's windows.
func (c *Camera) SetBoxes(list []core.Window) error {
	list, err := CheckWindows(list)
	if err != nil {
		return err
	}
	c.Window, c.Windows = core.Window{}, ""
	switch {
	case len(list) == 1:
		c.Window = list[0]
	case len(list) > 1:
		c.Windows = newWindows(list)
	}
	// A box takes the whole-picture choice back. A "box" that is the whole
	// picture is no box, so saving an untouched page keeps the choice.
	if len(c.Boxes()) > 0 {
		c.WholePicture = false
	}
	return nil
}

// Watched is the stream the bird finder reads for this camera and the width
// its frames are shrunk to (0 for the stream's own). That is the camera's small
// stream, unless a window is to be cut from the large one: then the large
// stream is read, and its frames are shrunk to the finder's size so that
// everything after the finder works as it does on a small stream.
func (c Camera) Watched() (address string, maxWidth int) {
	large := slices.ContainsFunc(c.Boxes(), func(w core.Window) bool { return w.FromLarge })
	if large && c.LargeURL != "" {
		return c.LargeURL, cmp.Or(c.MaxWidth, core.DetSize)
	}
	return c.URL, c.MaxWidth
}

// ParseWindows reads windows written as ParseWindow reads one, separated by
// semicolons.
func ParseWindows(text string) ([]core.Window, error) {
	var list []core.Window
	for _, part := range strings.Split(text, ";") {
		w, err := ParseWindow(part)
		if err != nil {
			return nil, err
		}
		list = append(list, w)
	}
	return CheckWindows(list)
}

// ParseWindow reads "x0,y0,x1,y1", fractions of the picture, and checks it.
func ParseWindow(text string) (core.Window, error) {
	parts := strings.Split(text, ",")
	var v [4]float64
	bad := errors.New("A window is four numbers from 0 to 1: left,top,right,bottom.")
	if len(parts) != len(v) {
		return core.Window{}, bad
	}
	for i, p := range parts {
		n, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return core.Window{}, bad
		}
		v[i] = n
	}
	w := core.Window{X0: v[0], Y0: v[1], X1: v[2], Y1: v[3]}
	if w.X1 == 0 && w.Y1 == 0 && w.Whole() {
		// All zeroes typed out is a slip, not the whole picture.
		return core.Window{}, bad
	}
	return CheckWindow(w)
}
