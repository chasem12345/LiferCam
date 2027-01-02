package web

// Birds heard (internal/sound), on the pages. What is heard is kept apart from
// what is seen: it joins no list of birds seen and makes nothing to check. A
// species the owner ruled out at the feeder is not listed as heard either; its
// rows stay, so undoing the ruling brings them back.

import (
	"strings"
	"time"

	"lifercam/internal/store"
)

// heardMargin is how long before and after a visit a bird heard still counts
// as heard during it.
const heardMargin = 30 * time.Second

type heardView struct {
	Name, Sci, Link string
	Times           string // "once", "4 times"
	First, Last     string
	Listen          string // where its sounds of the day are, on the day page
	N               int    // how many times
	id              string
	last            time.Time
}

func timesText(n int) string {
	if n == 1 {
		return "once"
	}
	return plural(n, "time", "times")
}

// notRuledOut drops the species the feeder's list says are never here.
func (s *Server) notRuledOut(heard []store.HeardSpecies) ([]store.HeardSpecies, error) {
	if len(heard) == 0 {
		return nil, nil
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return nil, err
	}
	var out []store.HeardSpecies
	for _, h := range heard {
		if fe[h.Species].Answer != store.AnswerNever {
			out = append(out, h)
		}
	}
	return out, nil
}

func (s *Server) heardView(h store.HeardSpecies, layout string) heardView {
	return heardView{id: h.Species, Name: s.name(h.Species), Sci: s.sci(h.Species), Link: speciesLink(h.Species), Times: timesText(h.Times),
		First: h.First.In(s.loc()).Format(layout), Last: h.Last.In(s.loc()).Format(layout), N: h.Times, last: h.Last}
}

// heardOnDay is the day page's list: a line a species, the most often heard
// first.
func (s *Server) heardOnDay(run string, day, next time.Time) ([]heardView, error) {
	heard, err := s.Store.HeardIn(run, day, next)
	if err != nil {
		return nil, err
	}
	if heard, err = s.notRuledOut(heard); err != nil {
		return nil, err
	}
	var out []heardView
	for _, h := range heard {
		v := s.heardView(h, clockFmt)
		v.Listen = heardLink(day, run, h.Species)
		out = append(out, v)
	}
	return out, nil
}

// heardTimes calls fn with the species and start of each run of sound of a
// day that counts as heard: not taken out, not held back, not ruled out.
func (s *Server) heardTimes(run string, day, next time.Time, fn func(species string, at time.Time)) error {
	runs, err := s.Store.HeardRuns(run, day, next)
	if err != nil || len(runs) == 0 {
		return err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return err
	}
	for _, h := range runs {
		if !h.NotBird && fe[h.Species].Answer != store.AnswerNever {
			fn(h.Species, h.Start)
		}
	}
	return nil
}

// heardDuring names the species the visit's camera heard around a visit, and
// marks the visit's own. Only a live visit has any: a replay of that day's
// footage must not borrow what was heard live.
func (s *Server) heardDuring(e store.EffVisit) (string, error) {
	run, ok, err := s.Store.RunByID(e.Run)
	if err != nil || !ok || run.Mode != "live" {
		return "", err
	}
	ids, err := s.Store.HeardNear(e.Camera, e.Start.Add(-heardMargin), e.End.Add(heardMargin))
	if err != nil || len(ids) == 0 {
		return "", err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return "", err
	}
	var names []string
	for _, id := range ids {
		switch {
		case id == e.Species:
			// The visit's own bird is said first.
			names = append([]string{s.name(id) + " (this visit's bird)"}, names...)
		case fe[id].Answer != store.AnswerNever:
			names = append(names, s.name(id))
		}
	}
	return strings.Join(names, ", "), nil
}
