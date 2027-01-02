package web

// Birds heard (internal/sound), on the pages. A detection heard is a full
// detection, as a visit is (see internal/store, heard.go): it is in the day's
// feed, and it counts once its species is answered yes. A species first heard
// waits on the Check page as one first seen does. A species the owner ruled out
// at the feeder is not listed as heard; its rows stay, so undoing the ruling
// brings them back.

import (
	"sort"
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
	Waiting         bool   // its species has no yes yet, so these do not count
	id              string
	last            time.Time
}

func timesText(n int) string {
	if n == 1 {
		return "once"
	}
	return plural(n, "time", "times")
}

func (s *Server) heardView(h store.HeardSpecies, layout string) heardView {
	return heardView{id: h.Species, Name: s.name(h.Species), Sci: s.sci(h.Species), Link: speciesLink(h.Species), Times: timesText(h.Times),
		First: h.First.In(s.loc()).Format(layout), Last: h.Last.In(s.loc()).Format(layout), N: h.Times, Waiting: !h.Counted, last: h.Last}
}

// heardOnDay is a day's list: a line a species, the most often heard first.
func (s *Server) heardOnDay(run string, day, next time.Time) ([]heardView, error) {
	heard, err := s.Store.HeardIn(run, day, next)
	if err != nil {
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

// dayHeard is what was heard on a day, sorted out by the counting rule.
type dayHeard struct {
	detections []store.HeardRun // newest first, counted or waiting
	taken      []store.HeardRun // taken out by the owner ("not this bird")
	counted    map[string]bool  // species answered yes
	species    []heardView      // the detections by species, the most often heard first
	any        bool             // any run of sound at all, taken out ones included
}

// heardDay reads a day's runs of sound, of one camera or microphone when
// camera is not "".
func (s *Server) heardDay(run, camera string, day, next time.Time) (dayHeard, error) {
	var d dayHeard
	runs, err := s.Store.HeardRuns(run, day, next)
	if err != nil || len(runs) == 0 {
		return d, err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return d, err
	}
	d.counted = map[string]bool{}
	by := map[string]*store.HeardSpecies{}
	for _, h := range runs {
		if camera != "" && h.Camera != camera {
			continue
		}
		d.any = true
		switch {
		case fe[h.Species].Answer == store.AnswerNever:
			continue
		case h.NotBird:
			d.taken = append(d.taken, h)
			continue
		}
		d.detections = append(d.detections, h)
		counted := fe[h.Species].Answer == store.AnswerYes
		d.counted[h.Species] = counted
		sp := by[h.Species]
		if sp == nil {
			sp = &store.HeardSpecies{Species: h.Species, First: h.Start, Last: h.End, Counted: counted}
			by[h.Species] = sp
		}
		sp.Times++
		if h.Start.Before(sp.First) {
			sp.First = h.Start
		}
		if h.End.After(sp.Last) {
			sp.Last = h.End
		}
	}
	list := make([]store.HeardSpecies, 0, len(by))
	for _, sp := range by {
		list = append(list, *sp)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Times != b.Times {
			return a.Times > b.Times
		}
		if !a.Last.Equal(b.Last) {
			return a.Last.After(b.Last)
		}
		return a.Species < b.Species
	})
	for _, h := range list {
		v := s.heardView(h, clockFmt)
		v.Listen = heardLink(day, run, h.Species)
		d.species = append(d.species, v)
	}
	return d, nil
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
	var names []string
	for _, id := range ids {
		switch {
		case id == e.Species:
			// The visit's own bird is said first.
			names = append([]string{s.name(id) + " (this visit's bird)"}, names...)
		default:
			names = append(names, s.name(id))
		}
	}
	return strings.Join(names, ", "), nil
}
