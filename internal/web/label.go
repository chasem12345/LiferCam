package web

// The Label page: one sighting at a time from a sample, for the owner to say
// what it really was, with big buttons for a phone (store/label.go says how the
// sample is drawn).

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"lifercam/internal/store"
)

func (s *Server) labelRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /label", s.label)
	mux.HandleFunc("POST /label/mark", s.guard(s.labelMark))
	mux.HandleFunc("POST /label/skip", s.guard(s.labelSkip))
	mux.HandleFunc("POST /label/undo", s.guard(s.labelUndo))
	mux.HandleFunc("POST /label/unskip", s.guard(s.labelUnskip))
}

type labelGuess struct {
	guessView
	Key string
}

type labelData struct {
	Page
	Found              bool
	Run, ID            string
	Big                string
	Pics               []string
	When, Camera, Name string
	Sub                string
	Count              int
	Right              string // the program's name, "" when it gave none
	Guesses            []labelGuess
	NamesURL           string
	Tally              store.LabelTally
	Counts             string
}

func (s *Server) label(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Label · LiferCam", "check")
	if err != nil {
		fail(w, err)
		return
	}
	d := labelData{Page: pg, NamesURL: s.namesURL()}
	if d.Tally, err = s.Store.LabelCounts(s.startOfDay(s.now())); err != nil {
		fail(w, err)
		return
	}
	by := d.Tally.ByVerdict
	d.Counts = fmt.Sprintf("%d right, %d another bird, %d not a bird, %d can't tell",
		by[store.VerdictRight], by[store.VerdictRenamed], by[store.VerdictNotBird], by[store.VerdictUnclear])

	ref, found, err := s.Store.NextToLabel(store.VisitRef{Run: r.URL.Query().Get("run"), ID: r.URL.Query().Get("id")})
	if err != nil {
		fail(w, err)
		return
	}
	if found {
		if err := s.fillLabel(&d, ref); err != nil {
			fail(w, err)
			return
		}
	}
	// Going back must not show a sighting that is answered already.
	w.Header().Set("Cache-Control", "no-store")
	render(w, r, labelTmpl, d)
}

func (s *Server) fillLabel(d *labelData, ref store.VisitRef) error {
	v, tracks, ok, err := s.Store.Visit(ref.Run, ref.ID)
	if err != nil || !ok {
		return err
	}
	cands, err := s.Store.CandidatesOf(ref.Run, ref.ID)
	if err != nil {
		return err
	}
	d.Found, d.Run, d.ID = true, ref.Run, ref.ID
	d.Big, d.Camera, d.Count = mediaURL(v.BestFile), v.Camera, v.Count
	d.When = v.Start.In(s.loc()).Format(dateFormat) + ", " + v.Start.In(s.loc()).Format(clockFmt)

	var shots []store.ShotRow
	for _, t := range tracks {
		shots = append(shots, t.Shots...)
	}
	sort.SliceStable(shots, func(i, j int) bool { return shots[i].Quality > shots[j].Quality })
	for _, sh := range shots {
		if sh.File != v.BestFile && len(d.Pics) < 2 {
			d.Pics = append(d.Pics, mediaURL(sh.File))
		}
	}

	switch {
	case v.Species != "":
		d.Right = s.name(v.Species)
		d.Name, d.Sub = d.Right, pct(v.P)+" sure"
	case len(cands) > 0 && cands[0].P >= s.CouldBeMin:
		d.Name, d.Sub = s.name(""), "could be "+s.name(cands[0].ID)
	default:
		d.Name = s.name("")
	}
	// Keys 2 and 3 are the guesses, whether or not there is a name to be Right.
	for i, g := range s.guesses(cands, v.Species, 2) {
		d.Guesses = append(d.Guesses, labelGuess{g, fmt.Sprint(i + 2)})
	}
	return nil
}

func (s *Server) labelMark(w http.ResponseWriter, r *http.Request) {
	run, id, verdict := r.PostFormValue("run"), r.PostFormValue("id"), r.PostFormValue("verdict")
	species := ""
	switch verdict {
	case store.VerdictRight, store.VerdictNotBird, store.VerdictUnclear:
	case store.VerdictRenamed:
		if to := r.PostFormValue("to"); to == "typed" {
			typed := strings.TrimSpace(r.PostFormValue("typed"))
			found := false
			if species, found = s.lookup(typed); !found {
				s.refuse(w, r, fmt.Sprintf("The program does not know a bird called %q. Pick a name from the list as you type, or press Can't tell.", typed))
				return
			}
		} else if s.known(to) {
			species = to
		} else {
			s.refuse(w, r, "That is not a species the program knows.")
			return
		}
	default:
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	err := s.Store.LabelVisit(run, id, verdict, species)
	if errors.Is(err, store.ErrLabelled) {
		s.refuse(w, r, "That sighting is answered already. Use Undo, or change it on the visit's own page.")
		return
	}
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirect(w, r, "/label")
}

func (s *Server) labelSkip(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.SkipLabel(r.PostFormValue("run"), r.PostFormValue("id")); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirect(w, r, "/label")
}

func (s *Server) labelUndo(w http.ResponseWriter, r *http.Request) {
	ref, ok, err := s.Store.UndoLabel()
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	to := "/label"
	if ok { // show the one that was taken back
		to += "?" + url.Values{"run": {ref.Run}, "id": {ref.ID}}.Encode()
	}
	redirect(w, r, to)
}

func (s *Server) labelUnskip(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.UnskipLabels(); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirect(w, r, "/label")
}
