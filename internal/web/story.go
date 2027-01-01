package web

// The day page's story: its highlights and its dawn chorus. The figures are
// worked out in internal/stats.

import (
	"fmt"
	"net/url"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
	"lifercam/internal/sun"
)

// dayHighlights is the first bird of the day, its busiest hour, and what was
// new to the feeder or else the rarest visitor. species are the day's counted
// ones, most visits first.
func (s *Server) dayHighlights(day time.Time, visits []store.EffVisit, species []speciesView, hours [24]int) ([]fact, error) {
	var first store.EffVisit
	for _, e := range visits {
		if e.Counted && (first.Species == "" || e.Start.Before(first.Start)) {
			first = e
		}
	}
	if first.Species == "" {
		return nil, nil
	}
	out := []fact{{Name: "First bird", Value: s.name(first.Species), Note: "at " + first.Start.In(s.loc()).Format(clockFmt)}}
	busiest := 0
	for h, n := range hours {
		if n > hours[busiest] {
			busiest = h
		}
	}
	out = append(out, fact{Name: "Busiest hour", Value: hourName(busiest) + " to " + hourName((busiest+1)%24),
		Note: plural(hours[busiest], "visit", "visits")})

	var newNames, old []string
	for _, sp := range species {
		_, before, err := s.Store.LastCountedBefore("", sp.id, day)
		if err != nil {
			return nil, err
		}
		if before {
			old = append(old, sp.id)
		} else {
			newNames = append(newNames, sp.Name)
		}
	}
	if len(newNames) > 0 {
		return append(out, fact{Name: "New to the feeder", Value: list(newNames, 3)}), nil
	}
	rare, ok, err := stats.Rarest(s.Store, old, day, s.loc())
	if err != nil {
		return nil, err
	}
	if ok {
		out = append(out, fact{Name: "Rarest visitor", Value: s.name(rare.Species),
			Note: fmt.Sprintf("seen on %d of %s", rare.Seen, plural(rare.Watched, "day", "days"))})
	}
	return out, nil
}

// dayDawnShown is how many species the day page's dawn chorus lists.
const dayDawnShown = 8

type chorusRow struct{ Time, Name, Link, How, Sun string }

type dawnCard struct {
	Note        string // said when there are no rows
	Rows        []chorusRow
	More        int    // species left off
	SummaryLink string // this day's summary
}

// fromSunrise says how many minutes a time is from sunrise.
func fromSunrise(off time.Duration) string {
	switch m := int(off / time.Minute); {
	case m < 0:
		return fmt.Sprintf("%d min before sunrise", -m)
	case m > 0:
		return fmt.Sprintf("%d min after sunrise", m)
	}
	return "at sunrise"
}

// dawnCard is the dawn chorus of the day shown; nil for a day yet to come.
func (s *Server) dawnCard(day time.Time, visits []store.EffVisit) (*dawnCard, error) {
	now := s.now()
	today := s.startOfDay(now)
	if day.After(today) {
		return nil, nil
	}
	c := &dawnCard{SummaryLink: "/summary?" + url.Values{"from": {day.Format(dayFormat)}, "to": {day.Format(dayFormat)}}.Encode()}
	where, _ := sunPlace(s.whereabouts())
	if where == nil {
		c.Note = "The dawn chorus needs the time of sunrise, so LiferCam needs to know where the feeder is."
		return c, nil
	}
	on := where.SunOn(day, s.loc())
	if on.Kind != sun.Normal {
		c.Note = "There is no dawn chorus: the sun does not rise or set on this day."
		return c, nil
	}
	from, to := on.Rise.Add(-stats.DayDawnBefore), on.Rise.Add(stats.DayDawnAfter)
	if from.After(now) {
		c.Note = "The dawn chorus starts around " + from.In(s.loc()).Format(clockFmt) + "."
		return c, nil
	}
	var counted []store.Counted
	for _, e := range visits {
		if e.Counted {
			counted = append(counted, store.Counted{Species: e.Species, Start: e.Start, End: e.End})
		}
	}
	firsts, err := stats.Chorus(s.Store, counted, from, to)
	if err != nil {
		return nil, err
	}
	switch {
	case len(firsts) > 0:
	case to.After(now):
		c.Note = "No bird has been seen or heard around sunrise yet."
	default:
		c.Note = "No bird was seen or heard around sunrise."
	}
	for i, f := range firsts {
		if i == dayDawnShown {
			c.More = len(firsts) - i
			break
		}
		how := "seen"
		if f.Heard {
			how = "heard"
		}
		c.Rows = append(c.Rows, chorusRow{Time: f.At.In(s.loc()).Format(clockFmt), Name: s.name(f.Species),
			Link: speciesLink(f.Species), How: how, Sun: fromSunrise(stats.After(f.At, on.Rise))})
	}
	return c, nil
}
