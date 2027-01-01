package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"lifercam/internal/core"
)

// The named areas of a camera's picture, kept with the camera in the settings
// file.

const (
	MaxAreas    = 8
	MaxAreaName = 30
	// minAreaSide is the smallest side of an area, as a share of the picture: a
	// smaller one is a slip of the finger.
	minAreaSide = 0.01
)

// Areas is a camera's list of areas. It is held as text so that Camera can
// still be compared with ==, and is written in the file as an ordinary list.
type Areas string

// NewAreas makes the value for a list. The list should have passed CheckAreas.
func NewAreas(list []core.Area) Areas {
	if len(list) == 0 {
		return ""
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return "" // only a number that is not one, which CheckAreas refuses
	}
	return Areas(raw)
}

// List is the areas, nil when there are none.
func (a Areas) List() []core.Area {
	var out []core.Area
	if a != "" {
		json.Unmarshal([]byte(a), &out) //nolint:errcheck // made by NewAreas
	}
	return out
}

// MarshalJSON writes the list.
func (a Areas) MarshalJSON() ([]byte, error) {
	if a == "" {
		return []byte("[]"), nil
	}
	return []byte(a), nil
}

// UnmarshalJSON reads the list.
func (a *Areas) UnmarshalJSON(raw []byte) error {
	var list []core.Area
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	*a = NewAreas(list)
	return nil
}

// CheckAreas tidies the names of a list and says in plain words what is wrong
// with it.
func CheckAreas(list []core.Area) ([]core.Area, error) {
	if len(list) > MaxAreas {
		return nil, fmt.Errorf("A camera can have at most %d areas.", MaxAreas)
	}
	out := make([]core.Area, 0, len(list))
	seen := map[string]bool{}
	for _, a := range list {
		a.Name = strings.TrimSpace(a.Name)
		switch {
		case a.Name == "":
			return nil, errors.New("Give every area a name.")
		case !utf8.ValidString(a.Name) || strings.ContainsFunc(a.Name, func(r rune) bool { return !unicode.IsGraphic(r) }):
			return nil, errors.New("An area's name cannot hold line breaks or other hidden characters.")
		case utf8.RuneCountInString(a.Name) > MaxAreaName:
			return nil, fmt.Errorf("An area's name can be at most %d characters.", MaxAreaName)
		case seen[strings.ToLower(a.Name)]:
			return nil, errors.New("Two areas have the same name. Give each its own.")
		}
		seen[strings.ToLower(a.Name)] = true
		for _, v := range []float64{a.X0, a.Y0, a.X1, a.Y1} {
			// Written this way round, "not a number" is refused too.
			if !(v >= 0 && v <= 1) || math.IsInf(v, 0) {
				return nil, errors.New("An area reaches outside the picture.")
			}
		}
		if !(a.X1-a.X0 >= minAreaSide && a.Y1-a.Y0 >= minAreaSide) {
			return nil, errors.New("An area is too small. Draw it larger.")
		}
		out = append(out, a)
	}
	return out, nil
}

// SameStreams says whether two cameras are watched in the same way, so that
// one can stand for the other without starting the camera again. Areas are
// read as each bird is named and do not count, and nor does WholePicture, which
// only the pages read.
func (c Camera) SameStreams(o Camera) bool {
	c.Areas, o.Areas = "", ""
	c.WholePicture, o.WholePicture = false, false
	c.Filter, o.Filter = SoundFilter{}, SoundFilter{} // applied by the listening, live
	return c == o
}
