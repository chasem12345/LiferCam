package core

// Area is a named rectangle on a camera's picture ("Feeder", "Bath"). Its
// sides are fractions of the picture, 0 at the left and top and 1 at the right
// and bottom, so it stays in place when the stream changes size.
type Area struct {
	Name string  `json:"name"`
	X0   float64 `json:"x0"`
	Y0   float64 `json:"y0"`
	X1   float64 `json:"x1"`
	Y1   float64 `json:"y1"`
}

// AreaAt is the name of the area that holds the point (x, y), given as
// fractions of the picture, or "" when none does. A point on an edge is inside.
// Where areas overlap the smallest one wins: a tray drawn inside a garden is
// the more exact answer. Of two the same size, the first in the list.
func AreaAt(areas []Area, x, y float64) string {
	name, best := "", 0.0
	for _, a := range areas {
		if !(x >= a.X0 && x <= a.X1 && y >= a.Y0 && y <= a.Y1) {
			continue
		}
		if size := (a.X1 - a.X0) * (a.Y1 - a.Y0); name == "" || size < best {
			name, best = a.Name, size
		}
	}
	return name
}

// AreaOf is the area a bird was in: the one that holds the centre of its box
// on most of its kept pictures, "" for none of them. Pictures that are evenly
// split go by the best one, which comes first.
func AreaOf(areas []Area, shots []Shot) string {
	if len(areas) == 0 {
		return ""
	}
	votes := map[string]int{}
	var order []string
	for _, s := range shots {
		if s.FrameW <= 0 || s.FrameH <= 0 {
			continue
		}
		x, y := s.Box.Centre()
		a := AreaAt(areas, x/float64(s.FrameW), y/float64(s.FrameH))
		if votes[a] == 0 {
			order = append(order, a)
		}
		votes[a]++
	}
	name, best := "", 0
	for _, a := range order {
		if votes[a] > best {
			name, best = a, votes[a]
		}
	}
	return name
}
