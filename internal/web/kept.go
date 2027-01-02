package web

// The Kept page: a shelf of each species' first and newest visit, and the
// visits the owner keeps for good. Both are the visits clearing never takes
// anything from (store/clear.go).

import (
	"net/http"
	"slices"
	"strings"

	"lifercam/internal/store"
)

const keptDate = dateFormat + ", " + clockFmt

// keptCard is one visit on the page.
type keptCard struct {
	Label     string // "First visit", "Newest visit", "" in the kept list
	Name      string
	Link, Pic string
	When      string
	Clip      string // "" for none
	// The clip's frame times' address and the start of a saved picture's name.
	Frames, Still string
}

type keptRow struct {
	Name, Page string // Page is the species' own page, "" for none
	Cards      []keptCard
}

type keptData struct {
	Page
	Shelf, Kept []keptRow
}

func (s *Server) keptCard(e store.EffVisit, label, name string) keptCard {
	c := keptCard{Label: label, Name: name, Link: visitLink(store.VisitRef{Run: e.Run, ID: e.ID}),
		Pic: mediaURL(e.BestFile), When: e.Start.In(s.loc()).Format(keptDate), Clip: mediaURL(e.ClipFile)}
	if e.ClipFile != "" {
		c.Frames, c.Still = clipFramesLink(e.Run, e.ID), s.stillName(e.Species, e.NotBird, e.Start)
	}
	return c
}

func (s *Server) kept(w http.ResponseWriter, r *http.Request) {
	shelf, err := s.Store.Shelf()
	if err != nil {
		fail(w, err)
		return
	}
	kept, err := s.Store.KeptVisits()
	if err != nil {
		fail(w, err)
		return
	}
	pg, err := s.page(r, "Kept · LiferCam", "list")
	if err != nil {
		fail(w, err)
		return
	}
	d := keptData{Page: pg}
	for _, sh := range shelf {
		name := s.name(sh.Species)
		row := keptRow{Name: name, Page: speciesLink(sh.Species)}
		if sh.First.Run == sh.Newest.Run && sh.First.ID == sh.Newest.ID {
			row.Cards = []keptCard{s.keptCard(sh.First, "First and newest visit", name)}
		} else {
			row.Cards = []keptCard{s.keptCard(sh.First, "First visit", name), s.keptCard(sh.Newest, "Newest visit", name)}
		}
		d.Shelf = append(d.Shelf, row)
	}
	slices.SortFunc(d.Shelf, func(a, b keptRow) int { return strings.Compare(a.Name, b.Name) })

	// Grouped by what each visit is now; the order within a group stays newest
	// first. Birds with no name and "not a bird" come last.
	groups := map[string]*keptRow{}
	var named, other []string
	for _, e := range kept {
		name, page := s.name(e.Species), ""
		if e.NotBird {
			name = "Not a bird"
		}
		if e.Species != "" {
			page = speciesLink(e.Species)
		}
		g := groups[name]
		if g == nil {
			g = &keptRow{Name: name, Page: page}
			groups[name] = g
			if page != "" {
				named = append(named, name)
			} else {
				other = append(other, name)
			}
		}
		g.Cards = append(g.Cards, s.keptCard(e, "", name))
	}
	slices.Sort(named)
	slices.Sort(other)
	for _, name := range append(named, other...) {
		d.Kept = append(d.Kept, *groups[name])
	}
	render(w, r, keptTmpl, d)
}
