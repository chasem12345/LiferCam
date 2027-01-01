package web

// Where the sun stands on a chart of one day: night shaded and a line at
// sunrise and at sunset. A chart runs by the clock from midnight to midnight,
// as the hours under it do.

import (
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/sun"
)

// span is a stretch across a chart, as shares of its width.
type span struct{ X, W string }

// mark is an upright line on a chart.
type mark struct{ X, Title string }

// daySun is the sun of one day as shares of that day's clock. Rise and Set are
// kept within 0 and 1.
type daySun struct {
	Rise, Set     float64
	RiseAt, SetAt time.Time
	day           time.Time
	kind          sun.Kind
}

// clockShare is how far through the day that starts at day the clock stands at
// t: 0 before it, 1 after it.
func clockShare(day, t time.Time) float64 {
	t = t.In(day.Location())
	switch y, m, d := day.Date(); {
	case t.Before(day):
		return 0
	case !t.Before(time.Date(y, m, d+1, 0, 0, 0, 0, day.Location())):
		return 1
	}
	return float64(t.Hour()*3600+t.Minute()*60+t.Second()) / 86400
}

func (s *Server) sunAt(where stats.Where, day time.Time) *daySun {
	day = s.startOfDay(day)
	on := where.SunOn(day, s.loc())
	d := &daySun{day: day, kind: on.Kind}
	if on.Kind == sun.Normal {
		d.RiseAt, d.SetAt = on.Rise.In(s.loc()), on.Set.In(s.loc())
		d.Rise, d.Set = clockShare(day, on.Rise), clockShare(day, on.Set)
	}
	return d
}

// sunOn is the sun on a day where the feeder is; nil when that is not known.
func (s *Server) sunOn(day time.Time) *daySun {
	where, _ := sunPlace(s.whereabouts())
	if where == nil {
		return nil
	}
	return s.sunAt(*where, day)
}

// across is the stretch from share a to share b of the day; ok is false when
// there is none of it.
func across(a, b float64) (span, bool) {
	a, b = max(a, 0), min(b, 1)
	if b <= a {
		return span{}, false
	}
	return span{share(a), share(b - a)}, true
}

// night is the stretches with no sun.
func (d *daySun) night() []span {
	var out []span
	add := func(a, b float64) {
		if x, ok := across(a, b); ok {
			out = append(out, x)
		}
	}
	switch {
	case d == nil || d.kind == sun.AlwaysUp:
	case d.kind == sun.AlwaysDown:
		add(0, 1)
	default:
		add(0, d.Rise)
		add(d.Set, 1)
	}
	return out
}

// lines are sunrise and sunset, where they fall within the day.
func (d *daySun) lines() []mark {
	if d == nil || d.kind != sun.Normal {
		return nil
	}
	var out []mark
	add := func(at float64, name string, t time.Time) {
		if at > 0 && at < 1 {
			out = append(out, mark{share(at), name + " " + t.Format(clockFmt)})
		}
	}
	add(d.Rise, "Sunrise", d.RiseAt)
	add(d.Set, "Sunset", d.SetAt)
	return out
}

// shade puts the sun on a chart of the hours of a day. Either may be nil.
func (c *chart) shade(d *daySun) {
	if c == nil || d == nil {
		return
	}
	c.Night, c.Suns = d.night(), d.lines()
	for _, l := range c.Suns {
		c.Label += " " + l.Title + "."
	}
}
