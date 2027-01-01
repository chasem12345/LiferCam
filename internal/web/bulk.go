package web

// The day page's filters and Select mode: one action on many visits at once,
// and deleting visits for good. Every action is one POST to /visits/bulk; the
// ticks are a plain form, so it all works without scripts.

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"lifercam/internal/store"
)

// bulkBody is room for MaxBulk ticked visits.
const bulkBody = 1 << 20

func (s *Server) bulkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /visits/bulk", s.guardUpTo(bulkBody, s.bulk))
}

// pickValue is how a form names a visit. A run id holds no "|".
func pickValue(run, id string) string { return run + "|" + id }

func pickedVisits(values []string) ([]store.VisitRef, bool) {
	out := make([]store.VisitRef, 0, len(values))
	for _, v := range values {
		run, id, ok := strings.Cut(v, "|")
		if !ok || run == "" || id == "" {
			return nil, false
		}
		out = append(out, store.VisitRef{Run: run, ID: id})
	}
	return out, true
}

// bulk does one action to the ticked visits. "do" names it; a "to" button says
// what they were instead.
func (s *Server) bulk(w http.ResponseWriter, r *http.Request) {
	values := r.PostForm["v"]
	if len(values) == 0 {
		s.refuse(w, r, "Tick at least one visit first.")
		return
	}
	if len(values) > store.MaxBulk {
		s.refuse(w, r, "Tick at most 1000 visits at once.")
		return
	}
	refs, ok := pickedVisits(values)
	if !ok {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	action, species := r.PostFormValue("do"), ""
	if r.PostFormValue("to") != "" {
		if species, ok = s.target(w, r); !ok {
			return
		}
		action = store.BulkRenamed
	}
	switch action {
	case "delete":
		s.deleteVisits(w, r, refs)
		return
	case store.BulkRight, store.BulkNotBird, store.BulkRenamed, store.BulkClear, store.BulkKeep, store.BulkUnkeep:
	default:
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	c, err := s.Store.ApplyBulk(action, species, refs)
	switch {
	case errors.Is(err, store.ErrNoVisit):
		s.refuse(w, r, "One of those visits is not there any more, so nothing was changed. Reload the day and tick again.")
	case err != nil:
		s.storeFail(w, r, err)
	case c.ID == 0:
		redirectWith(w, r, url.Values{"same": {strconv.Itoa(c.Skipped)}})
	default:
		redirectWith(w, r, url.Values{"undo": {strconv.FormatInt(c.ID, 10)}})
	}
}

type deleteData struct {
	Page
	Question, Yes, Back string
	Picks               []string
}

// deleteVisits asks first, on a page of its own, and deletes on the second
// press. There is no undo.
func (s *Server) deleteVisits(w http.ResponseWriter, r *http.Request, refs []store.VisitRef) {
	refuse := func(err error) {
		var no store.NoDeleteError
		switch {
		case errors.As(err, &no) && no.Kept > 0:
			s.refuse(w, r, plural(no.Kept, "of these visits is", "of these visits are")+" kept for good, so nothing was deleted. Stop keeping first.")
		case errors.As(err, &no):
			s.refuse(w, r, plural(no.Open, "of these visits is", "of these visits are")+" still going on, so nothing was deleted. Delete once the bird has left.")
		case errors.Is(err, store.ErrNoVisit):
			s.refuse(w, r, "One of those visits is not there any more, so nothing was deleted. Reload the day and tick again.")
		case errors.Is(err, store.ErrClipFolder):
			s.refuse(w, r, "The folder a clip is in cannot be reached, so nothing was deleted. Mount the drive or share and try again.")
		default:
			s.storeFail(w, r, err)
		}
	}
	if r.PostFormValue("confirm") != "yes" {
		n, err := s.Store.CanDelete(refs, s.ActiveRun)
		if err != nil {
			refuse(err)
			return
		}
		d := deleteData{Page: Page{Title: "Delete · LiferCam", Active: "today"}, Back: safeNext(r.PostFormValue("next")),
			Question: "Delete this visit and its pictures? This cannot be undone.", Yes: "Yes, delete it"}
		if n > 1 {
			d.Question = "Delete " + strconv.Itoa(n) + " visits and their pictures? This cannot be undone."
			d.Yes = "Yes, delete " + strconv.Itoa(n) + " visits"
		}
		for _, ref := range refs {
			d.Picks = append(d.Picks, pickValue(ref.Run, ref.ID))
		}
		render(w, r, deleteTmpl, d)
		return
	}
	done, err := s.Store.DeleteVisits(refs, s.ActiveRun)
	if err != nil {
		refuse(err)
		return
	}
	redirectWith(w, r, url.Values{"deleted": {strconv.Itoa(done.Visits)}})
}

// bulkText says what a bulk action did.
func (s *Server) bulkText(c store.Change) string {
	n := plural(c.Visits, "visit", "visits")
	var text string
	switch c.Op.From {
	case store.BulkRight:
		text = n + " marked Right."
	case store.BulkNotBird:
		text = n + " marked Not a bird."
	case store.BulkRenamed:
		if c.Op.To == "" {
			text = n + " marked as not known."
		} else {
			text = n + " marked as " + s.name(c.Op.To) + "."
		}
	case store.BulkClear:
		text = "Your mark is cleared on " + n + "."
	case store.BulkKeep:
		text = n + " kept for good."
	case store.BulkUnkeep:
		text = n + " no longer kept."
	}
	return text + skippedText(c.Skipped)
}

func skippedText(n int) string {
	if n == 0 {
		return ""
	}
	return " " + plural(n, "visit had", "visits had") + " no name from the program to agree with and stayed as before."
}

// ---- the day page's filters and Select mode ----

// dayFilter narrows the list of visits. "" leaves that side open.
type dayFilter struct {
	species string // a species id, or "unknown"
	camera  string
	area    string // "in:" and an area's name, or "none"
}

func filterOf(q url.Values) dayFilter {
	return dayFilter{species: q.Get("species"), camera: q.Get("camera"), area: q.Get("area")}
}

func (f dayFilter) on() bool { return f != dayFilter{} }

func (f dayFilter) match(e store.EffVisit) bool {
	switch {
	case f.species == "unknown" && (e.Species != "" || e.NotBird):
		return false
	case f.species != "" && f.species != "unknown" && e.Species != f.species:
		return false
	case f.camera != "" && e.Camera != f.camera:
		return false
	case f.area == "none":
		return e.Area == ""
	case f.area != "":
		return f.area == "in:"+e.Area
	}
	return true
}

func (f dayFilter) add(q url.Values) {
	for k, v := range map[string]string{"species": f.species, "camera": f.camera, "area": f.area} {
		if v != "" {
			q.Set(k, v)
		}
	}
}

// selectView is what the day page shows of its filters and of Select mode.
type selectView struct {
	On, All        bool // Select mode, with every visit ticked
	Filtered       bool
	Shown, Total   int // visits listed and on the day
	Species        []option
	Cameras        []option
	Areas          []option
	Keep           []row // hidden fields of the filter form
	Link, AllLink  string
	Done, ClearAll string // out of Select mode; without the filters
	Guesses        []guessView
}

// selection builds the filter choices from everything on the day, and the
// links of Select mode.
func (s *Server) selection(r *http.Request, f dayFilter, camera, day, run string, visits []store.EffVisit, shown int) selectView {
	q := r.URL.Query()
	v := selectView{On: q.Get("select") != "", All: q.Get("select") == "all", Filtered: f.on(), Shown: shown, Total: len(visits)}
	link := func(sel string, filtered bool) string {
		u := url.Values{"day": {day}}
		if run != "" {
			u.Set("run", run)
		}
		if filtered {
			f.add(u)
		}
		// The camera of the day's buttons stays when the filters are cleared.
		if camera != "" {
			u.Set("camera", camera)
		}
		if sel != "" {
			u.Set("select", sel)
		}
		return "/?" + u.Encode()
	}
	v.Link, v.AllLink, v.Done, v.ClearAll = link("1", true), link("all", true), link("", true), link(q.Get("select"), false)
	v.Keep = []row{{"day", day}}
	if run != "" {
		v.Keep = append(v.Keep, row{"run", run})
	}
	if v.On {
		v.Keep = append(v.Keep, row{"select", "1"})
	}
	if camera != "" {
		v.Keep = append(v.Keep, row{"camera", camera})
	}

	species := map[string]int{}
	var cameras, areas []string
	unknown, noArea := false, false
	for _, e := range visits {
		switch {
		case e.Species != "":
			species[e.Species]++
		case !e.NotBird:
			unknown = true
		}
		if !slices.Contains(cameras, e.Camera) {
			cameras = append(cameras, e.Camera)
		}
		switch {
		case e.Area == "":
			noArea = true
		case !slices.Contains(areas, e.Area):
			areas = append(areas, e.Area)
		}
	}
	ids := make([]string, 0, len(species))
	for id := range species {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return s.name(ids[i]) < s.name(ids[j]) })
	add := func(to []option, value, text, chosen string) []option {
		return append(to, option{Value: value, Text: text, On: value == chosen})
	}
	if len(ids) > 1 || unknown && len(ids) > 0 || f.species != "" {
		v.Species = add(nil, "", "Every species", f.species)
		for _, id := range ids {
			v.Species = add(v.Species, id, s.name(id), f.species)
		}
		if unknown {
			v.Species = add(v.Species, "unknown", "Not named", f.species)
		}
	}
	if len(cameras) > 1 || f.camera != "" {
		slices.Sort(cameras)
		v.Cameras = add(nil, "", "Every camera", f.camera)
		for _, c := range cameras {
			v.Cameras = add(v.Cameras, c, c, f.camera)
		}
	}
	if len(areas) > 0 || f.area != "" {
		slices.Sort(areas)
		v.Areas = add(nil, "", "Every area", f.area)
		for _, a := range areas {
			v.Areas = add(v.Areas, "in:"+a, a, f.area)
		}
		if noArea {
			v.Areas = add(v.Areas, "none", "No named area", f.area)
		}
	}
	// "It was" offers the day's commonest species as buttons.
	sort.SliceStable(ids, func(i, j int) bool { return species[ids[i]] > species[ids[j]] })
	for _, id := range ids[:min(len(ids), 6)] {
		v.Guesses = append(v.Guesses, guessView{ID: id, Name: s.name(id)})
	}
	return v
}
