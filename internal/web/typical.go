package web

import (
	"strconv"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/sun"
)

// The line under a species' name that says when it typically comes.

// clockHour names a whole hour of the day and its half of the day.
func clockHour(h int) (number, half string) {
	switch h % 24 {
	case 0:
		return "midnight", ""
	case 12:
		return "noon", ""
	}
	half = "am"
	if h%24 > 12 {
		half = "pm"
	}
	return strconv.Itoa((h%24-1)%12 + 1), half
}

// hourSpan says "7 to 9 am" or "11 am to 2 pm".
func hourSpan(from, to int) string {
	a, ah := clockHour(from)
	b, bh := clockHour(to)
	if ah != "" && ah != bh {
		a += " " + ah
	}
	if bh != "" {
		b += " " + bh
	}
	return a + " to " + b
}

// typicalLine puts a run of hours (stats.Typical) into words, by where its
// middle falls between sunrise and sunset, which are clock times in hours. With
// no sun to go by (set not after rise) only the hours are said.
func typicalLine(from, to int, rise, set float64) string {
	span := hourSpan(from, to)
	if set <= rise {
		return "Busiest " + span + "."
	}
	switch at := (float64(from+to)/2 - rise) / (set - rise); {
	case float64(to) <= rise:
		return "Comes before sunrise: " + span + "."
	case float64(from) >= set:
		return "Comes after sunset: " + span + "."
	case float64(to-from) >= 0.6*(set-rise):
		return "Comes all through the day: " + span + "."
	case at < 0.3 && float64(from) <= rise+1.5:
		return "Early riser: busiest " + span + "."
	case at < 0.4:
		return "Busiest in the morning, " + span + "."
	case at <= 0.6:
		return "Busiest around midday, " + span + "."
	case at <= 0.72:
		return "Busiest in the afternoon, " + span + "."
	}
	return "Comes late in the day: " + span + "."
}

// typical is the line for a species' visits, "" when there are too few.
func (s *Server) typical(hours [24]int) string {
	from, to, ok := stats.Typical(hours)
	if !ok {
		return ""
	}
	var rise, set float64
	if where, _ := sunPlace(s.whereabouts()); where != nil {
		loc := s.loc()
		y, m, d := s.now().In(loc).Date()
		day := sun.On(time.Date(y, m, d, 12, 0, 0, 0, loc), where.Lat, where.Lon)
		if day.Kind == sun.Normal {
			clock := func(t time.Time) float64 {
				t = t.In(loc)
				return float64(t.Hour()) + float64(t.Minute())/60
			}
			rise, set = clock(day.Rise), clock(day.Set)
		}
	}
	return typicalLine(from, to, rise, set)
}
