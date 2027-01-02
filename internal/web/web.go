// Package web is LiferCam's local page: the day's visits with a picture and
// a name each, one visit in detail, the names that wait for the owner's check,
// the feeder's species list, and the pages of the bench (runs and sightings
// that did not become visits).
//
// The page has no password, by the owner's choice: it is for the home network.
// Everything that changes data is a POST that must come from this page itself
// (see guard), and answers with a redirect back.
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"lifercam/internal/about"
	"lifercam/internal/core"
	"lifercam/internal/keep"
	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// Names turns a species id into words. A Names that also has
// Lookup(name) (id, ok) and CommonNames() []string (see NameBook) lets the
// owner type a species name.
type Names interface {
	Common(id string) string
	Scientific(id string) string
}

// Server serves the page.
type Server struct {
	Store *store.Store
	Names Names
	// ActiveRun is the id of the run this program is making now ("" when it
	// only shows old runs). Status returns its live figures, any JSON value.
	ActiveRun string
	Status    func() any
	// Health returns how each live camera is doing (box.Health), any JSON value.
	// It is added to /status.json; no page shows it yet. May be nil.
	Health func() any
	// Version is the program's, and Started when it started; /status.json gives
	// them. Either may be left empty.
	Version string
	// Build is the state of the code this copy was built from, when known.
	Build   Build
	Started time.Time
	// CouldBeMin is the probability from which an unnamed bird's best guess is
	// shown as "could be".
	CouldBeMin float64
	// NameMin is the probability from which a bird is named. An unnamed bird
	// whose best guess reaches it was held back: its species has not been seen
	// clearly at the camera yet. Zero leaves that wording out.
	NameMin float64
	// Loc is the time zone times are shown in (nil = the computer's).
	Loc *time.Location
	// Now is the clock for "the last 30 days" and the like (nil = time.Now).
	Now func() time.Time
	// Hosts are more names the page answers to, next to IP addresses,
	// localhost and the computer's own name (see hosts.go).
	Hosts []string
	// ProxyFrom gives the address of the trusted proxy (Home Assistant's
	// machine), which may serve the page under a path prefix (prefix.go). It is
	// asked on each request; nil, or the zero address, is none. Other addresses
	// are answered as if there were no proxy.
	ProxyFrom func() netip.Addr
	// Suggest gives the species that can occur at this place, offered while a
	// name is typed. Nil, or an empty answer, offers every name.
	Suggest func() []string
	// Setup is behind the Settings pages; nil when this copy only shows earlier
	// days. It also says which names are sure enough, in place of NameMin.
	Setup Setup
	// Pictures measures the space the pictures take, for the Settings page;
	// nil leaves that line out.
	Pictures *keep.Meter
	// Live is behind the Live page; nil when this copy watches no camera.
	Live Live
	// Sound is behind the Sound page; nil when this copy listens to nothing.
	Sound SoundDesk

	clipDisk clipDisk // clipdisk.go

	// About is the text and photos kept about each species; nil shows none.
	About *about.Library
	// Months says how often a species is recorded in the owner's region, month
	// by month; false, or nil here, draws no chart.
	Months func(id string) (SpeciesMonths, bool)
	// Clean makes the cleaned-up version of a heard bird's recording, a WAV
	// file. Nil plays the recording as it is.
	Clean func(ctx context.Context, path string) ([]byte, error)

	cleans cleanCache
	// Where says where the feeder is, for sunrise and sunset on the summary; a
	// Setup that knows (LocationSetup) is asked instead.
	Where func() Whereabouts
}

func (s *Server) loc() *time.Location {
	if s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.day)
	mux.HandleFunc("GET /visit", s.visit)
	mux.HandleFunc("GET /visit/{run}/{id}", s.visitPath)
	mux.HandleFunc("POST /visit/mark", s.guard(s.visitMark))
	mux.HandleFunc("POST /visit/clear", s.guard(s.visitClear))
	mux.HandleFunc("POST /visit/keep", s.guard(s.visitKeep))
	mux.HandleFunc("GET /visit/frames", s.clipFrames)
	mux.HandleFunc("GET /kept", s.kept)
	mux.HandleFunc("GET /list.csv", s.listCSV)
	mux.HandleFunc("GET /day.csv", s.dayCSV)
	mux.HandleFunc("GET /check", s.check)
	mux.HandleFunc("POST /check/yes", s.guard(s.checkYes))
	mux.HandleFunc("POST /check/no", s.guard(s.checkNo))
	mux.HandleFunc("POST /check/undo", s.guard(s.checkUndo))
	mux.HandleFunc("GET /names.js", s.namesJS)
	mux.HandleFunc("GET /scrub.js", s.scrubJS)
	mux.HandleFunc("GET /mark.png", s.markFile)
	mux.HandleFunc("GET /list", s.list)
	mux.HandleFunc("POST /list/undo", s.guard(s.listUndo))
	mux.HandleFunc("GET /species", s.species)
	mux.HandleFunc("GET /about/photo", s.aboutPhotoFile)
	mux.HandleFunc("GET /loose", s.loose)
	mux.HandleFunc("GET /runs", s.runs)
	mux.HandleFunc("GET /status.json", s.status)
	mux.HandleFunc("GET /notices", s.notices)
	s.bulkRoutes(mux)
	s.setupRoutes(mux)
	s.liveRoutes(mux)
	s.soundRoutes(mux)
	s.heardRoutes(mux)
	s.summaryRoutes(mux)
	s.labelRoutes(mux)
	media := s.media()
	mux.HandleFunc("GET /media/", func(w http.ResponseWriter, r *http.Request) {
		// Said here: not every system's list of file types has it.
		if strings.HasSuffix(r.URL.Path, ".mp4") {
			w.Header().Set("Content-Type", "video/mp4")
		}
		media.ServeHTTP(w, r)
	})
	direct := onlyOwnHosts(allowedHosts(s.Hosts), mux)
	if s.ProxyFrom == nil {
		return direct
	}
	return behindProxy(s.ProxyFrom, mux, direct)
}

// media serves the picture folder, and the clips that are in a clip folder.
func (s *Server) media() http.Handler {
	local := http.StripPrefix("/media/", http.FileServer(http.Dir(s.Store.MediaDir())))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/media/")
		if !strings.HasSuffix(rel, ".mp4") {
			local.ServeHTTP(w, r)
			return
		}
		where, ok, err := s.Store.ClipPlace(rel)
		if err != nil {
			fail(w, err)
			return
		}
		if !ok || where == "" {
			local.ServeHTTP(w, r)
			return
		}
		// A folder that is away is a missing file like any other.
		f, err := s.Store.OpenAwayClip(where, rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, st.Name(), st.ModTime(), f)
	})
}

// ---- names ----

func (s *Server) name(id string) string {
	if id == "" {
		return "Unknown bird"
	}
	if s.Names != nil {
		if n := s.Names.Common(id); n != "" {
			return n
		}
	}
	return id
}

func (s *Server) sci(id string) string {
	if id == "" || s.Names == nil {
		return ""
	}
	return s.Names.Scientific(id)
}

// known says whether id is a species the program has a name for.
func (s *Server) known(id string) bool {
	return id != "" && s.Names != nil && s.Names.Common(id) != ""
}

func (s *Server) lookup(typed string) (string, bool) {
	if f, ok := s.Names.(finder); ok {
		return f.Lookup(typed)
	}
	return "", false
}

func fail(w http.ResponseWriter, err error) {
	http.Error(w, "LiferCam could not read its data: "+err.Error(), http.StatusInternalServerError)
}

// ---- small helpers ----

const (
	dayFormat  = "2006-01-02"
	dateFormat = "Mon 2 Jan 2006"
	clockFmt   = "3:04 pm"
)

func dur(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Second:
		return "under 1 s"
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

func pct(p float64) string { return fmt.Sprintf("%.0f%%", p*100) }

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (s *Server) startOfDay(t time.Time) time.Time {
	y, m, d := t.In(s.loc()).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, s.loc())
}

// spanText says when a species was seen: "Mon 2 Jan, 9:24 am to 11:02 am".
func (s *Server) spanText(a, b time.Time) string {
	a, b = a.In(s.loc()), b.In(s.loc())
	switch {
	case a.Format(dayFormat) != b.Format(dayFormat):
		return a.Format("Mon 2 Jan, 3:04 pm") + " to " + b.Format("Mon 2 Jan, 3:04 pm")
	case a.Format(clockFmt) == b.Format(clockFmt):
		return a.Format("Mon 2 Jan, 3:04 pm")
	}
	return a.Format("Mon 2 Jan, 3:04 pm") + " to " + b.Format(clockFmt)
}

func mediaURL(file string) string {
	if file == "" {
		return ""
	}
	return "/media/" + file
}

func visitLink(ref store.VisitRef) string {
	return "/visit?" + url.Values{"run": {ref.Run}, "id": {ref.ID}}.Encode()
}

// Page is what every page's template starts from.
type Page struct {
	Title, Active string
	CheckN        int    // how many cards wait on the Check page
	Refresh       bool   // the page reloads itself now and then
	Next          string // this page's own address, for the actions on it
	Notice        *notice
	NoCamera      bool // the day page offers to add one
	// NoBoxes are the day page's notices for cameras with no box.
	NoBoxes []noBox
}

func (s *Server) page(r *http.Request, title, active string) (Page, error) {
	cards, err := s.checkCards(0)
	if err != nil {
		return Page{}, err
	}
	n, err := s.noticeFor(r)
	if err != nil {
		return Page{}, err
	}
	return Page{Title: title, Active: active, CheckN: len(cards), Next: withoutNotice(r.URL), Notice: n}, nil
}

// ---- which day ----

// pickDay returns the start of the day to show: the one asked for, else (with
// run "" or a run) the day of the newest visit, else today. asked says the
// request named the day.
func (s *Server) pickDay(r *http.Request, run string) (day time.Time, asked bool, err error) {
	if d := r.URL.Query().Get("day"); d != "" {
		if t, err := time.ParseInLocation(dayFormat, d, s.loc()); err == nil {
			return t, true, nil
		}
	}
	var last time.Time
	var ok bool
	if run != "" {
		_, last, ok, err = s.Store.Span(run)
	} else {
		_, last, ok, err = s.Store.LiveSpan()
	}
	if err != nil {
		return time.Time{}, false, err
	}
	if run == "" {
		// A bird only heard today is shown today, not on the last day one was
		// seen.
		heard, any, err := s.Store.LastHeard()
		if err != nil {
			return time.Time{}, false, err
		}
		if any && (!ok || heard.After(last)) {
			last, ok = heard, true
		}
	}
	if !ok {
		last = s.now()
	}
	return s.startOfDay(last), false, nil
}

// runParam validates ?run=: "" for the default (every live run), else a run.
func (s *Server) runParam(r *http.Request) (store.Run, bool, error) {
	id := r.URL.Query().Get("run")
	if id == "" {
		return store.Run{}, true, nil
	}
	run, ok, err := s.Store.RunByID(id)
	return run, ok, err
}

// ---- views of visits ----

type tag struct{ Text, Class string }

type visitView struct {
	Link, Name, Sci, Pic string
	Start, End, Length   string
	Count                int
	Sure                 string // "93% sure", "named by you"
	Sub                  string // a line under the name
	Unknown, Open        bool
	Tracks               int
	Camera               string
	Tags                 []tag
	Area                 string // the named area of the picture, "" for none
	Pick                 string // how Select mode's forms name the visit
	ShowCamera           bool
}

// effP is how sure the page says it is: the owner's own name is certain.
func effP(e store.EffVisit) float64 {
	if e.Mark != nil && e.Mark.Verdict == store.VerdictRenamed {
		return 1
	}
	return e.P
}

func (s *Server) visitView(e store.EffVisit) visitView {
	vv := visitView{
		Link: visitLink(store.VisitRef{Run: e.Run, ID: e.ID}), Name: s.name(e.Species), Sci: s.sci(e.Species),
		Pic:   mediaURL(e.BestFile),
		Start: e.Start.In(s.loc()).Format(clockFmt), End: e.End.In(s.loc()).Format(clockFmt),
		Length: dur(e.End.Sub(e.Start)), Count: e.Count, Unknown: e.Species == "",
		// A visit that a cut-off run left open is not "here now".
		Open:   !e.Closed && e.Run == s.ActiveRun,
		Tracks: e.Tracks, Camera: e.Camera, Area: e.Area, Pick: pickValue(e.Run, e.ID),
	}
	if e.NotBird {
		vv.Name = "Not a bird"
	}
	switch {
	case e.Mark != nil && e.Mark.Verdict == store.VerdictRenamed && e.Species != "":
		vv.Sure = "named by you"
	case e.Species != "" && e.Mark != nil && e.Mark.Verdict == store.VerdictRight:
		vv.Sure = pct(e.P) + " sure, you said right"
	case e.Species != "":
		vv.Sure = pct(e.P) + " sure"
	}
	if e.RuledOut != "" {
		vv.Sub = "could be " + s.name(e.RuledOut) + ", ruled out"
	}
	switch {
	case e.Waiting:
		vv.Tags = append(vv.Tags, tag{"waiting for your yes", "wait"})
	case e.Mark != nil && e.Mark.Verdict == store.VerdictRenamed && e.Species == "":
		vv.Tags = append(vv.Tags, tag{"you said you do not know it", ""})
	case e.NotBird:
		vv.Tags = append(vv.Tags, tag{"you said not a bird", ""})
	}
	return vv
}

type speciesView struct {
	Name, Sci, Pic, Link string // Link is the visit of the picture
	Page                 string // the species' own page
	Regularity           string // on the Feeder list, when there is one
	BackAfter            int    // on the day page: days since it was last seen, 0 when not "back"
	Visits, MaxCount     int
	VisitsText           string
	First, Last          string
	firstT, lastT        time.Time
	bestP                float64
	id                   string
}

// speciesOf groups the counted visits by species, most visits first.
func (s *Server) speciesOf(visits []store.EffVisit) []speciesView {
	return s.speciesWhere(visits, func(e store.EffVisit) bool { return e.Counted })
}

// speciesWhere groups the visits that keep says by species, most visits first.
func (s *Server) speciesWhere(visits []store.EffVisit, keep func(store.EffVisit) bool) []speciesView {
	by := map[string]*speciesView{}
	for _, e := range visits {
		if !keep(e) {
			continue
		}
		sp := by[e.Species]
		if sp == nil {
			sp = &speciesView{id: e.Species, Page: speciesLink(e.Species), Name: s.name(e.Species), Sci: s.sci(e.Species), firstT: e.Start, lastT: e.End, bestP: -1}
			by[e.Species] = sp
		}
		sp.Visits++
		sp.MaxCount = max(sp.MaxCount, e.Count)
		if e.Start.Before(sp.firstT) {
			sp.firstT = e.Start
		}
		if e.End.After(sp.lastT) {
			sp.lastT = e.End
		}
		if p := effP(e); p > sp.bestP && e.BestFile != "" {
			sp.bestP, sp.Pic, sp.Link = p, mediaURL(e.BestFile), visitLink(store.VisitRef{Run: e.Run, ID: e.ID})
		}
	}
	out := make([]speciesView, 0, len(by))
	for _, sp := range by {
		sp.VisitsText = plural(sp.Visits, "visit", "visits")
		if sp.MaxCount > 1 {
			sp.VisitsText += fmt.Sprintf(", up to %d at once", sp.MaxCount)
		}
		out = append(out, *sp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Visits != out[j].Visits {
			return out[i].Visits > out[j].Visits
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// keptTag marks a visit the owner keeps for good.
func keptTag(v visitView, e store.EffVisit, kept map[store.VisitRef]bool) visitView {
	if kept[store.VisitRef{Run: e.Run, ID: e.ID}] {
		v.Tags = append(v.Tags, tag{"kept", "good"})
	}
	return v
}

// ---- the day ----

type dayData struct {
	Page
	Day, PrevLink, NextLink, TodayLink  string
	RunNote                             string // set when one run is shown, not the day across all live runs
	Live                                bool
	ShowCamera                          bool // the day has visits of more than one camera
	HereLines                           []string
	HereNames                           string
	Species                             []speciesView
	Tiles                               []tileView   // the species that count, then those waiting for a yes
	SeenN, HeardSpeciesN                int          // species that counted: seen, heard
	HeardN                              int          // detections heard that counted
	Detections                          int          // visits and detections heard that counted
	CameraLinks                         []cameraLink // none with one camera
	Visits, NotBirds                    []visitView
	Feed                                []feedItem  // visits and detections heard, newest first, as the chips say
	FeedChips                           []sortLink  // All, Seen, Heard
	FeedShow                            string      // "", "seen" or "heard"
	FeedEmpty                           string      // said when the feed is empty
	TakenOut                            []heardCard // sounds the owner took out ("not this bird")
	Heard                               []heardView
	HeardLink                           string // the day's sounds, "" when nothing was heard
	Listening                           bool   // this copy listens, so an empty Heard card is shown
	ChartTitle                          string
	Counted, SpeciesN, Unknown, Waiting int // Waiting: visits and detections heard
	Loose                               int
	LooseLink                           string
	FileLink                            string // this day as a file
	Highlights                          []fact // none when one run is shown or nothing counted
	Dawn                                *dawnCard
	SoftRefresh                         bool // reload now and then, but not while a sound plays
	CheckNew, CheckDoubtful             int
	Chart                               *chart // counted visits by hour, nil when there are none
	Sel                                 selectView
	NamesURL                            string
}

func dayLink(day time.Time, run string) string { return cameraDayLink(day, run, "") }

// cameraDayLink is dayLink for a day narrowed to one camera ("" for all).
func cameraDayLink(day time.Time, run, camera string) string {
	q := url.Values{"day": {day.Format(dayFormat)}}
	if run != "" {
		q.Set("run", run)
	}
	if camera != "" {
		q.Set("camera", camera)
	}
	return "/?" + q.Encode()
}

func (s *Server) day(w http.ResponseWriter, r *http.Request) {
	run, ok, err := s.runParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if runs, err := s.Store.Runs(1); err != nil {
		fail(w, err)
		return
	} else if len(runs) == 0 {
		render(w, r, emptyTmpl, Page{Title: "LiferCam", Active: "today", NoCamera: s.noCamera(), NoBoxes: s.noBoxes("/")})
		return
	}
	day, asked, err := s.pickDay(r, run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	next := day.AddDate(0, 0, 1)
	visits, err := s.Store.EffVisits(run.ID, day, next)
	if err != nil {
		fail(w, err)
		return
	}
	loose, err := s.Store.LooseCount(run.ID, day, next)
	if err != nil {
		fail(w, err)
		return
	}
	pg, err := s.page(r, "LiferCam", "today")
	if err != nil {
		fail(w, err)
		return
	}
	// With more than one camera, ?camera= narrows the whole day, not only the
	// list of visits.
	filter, camera := filterOf(r.URL.Query()), ""
	cameras := s.dayCameras(visits, filter.camera)
	if len(cameras) > 1 && filter.camera != "" {
		camera = filter.camera
		visits = slices.DeleteFunc(visits, func(e store.EffVisit) bool { return e.Camera != camera })
		filter.camera = ""
	}
	d := dayData{
		Page: pg, Day: day.Format(dateFormat), PrevLink: cameraDayLink(day.AddDate(0, 0, -1), run.ID, camera), NextLink: cameraDayLink(next, run.ID, camera),
		CameraLinks: cameraLinks(cameras, camera, day, asked, run.ID, r.URL.Query()),
		FileLink:    "/day.csv?" + url.Values{"day": {day.Format(dayFormat)}, "run": {run.ID}}.Encode(),
		Loose:       loose, LooseLink: "/loose?" + url.Values{"day": {day.Format(dayFormat)}, "run": {run.ID}}.Encode(),
	}
	if run.ID != "" {
		d.RunNote = fmt.Sprintf("Run %s (%s) only. ", run.ID, run.Mode)
		if run.ID == s.ActiveRun && run.Ended.IsZero() {
			d.RunNote += "Running now. "
		}
	}
	// "Here now" is for the running program, on the day it is running, shown
	// unless the owner asked for another day or another run.
	d.Live = s.ActiveRun != "" && (run.ID == "" || run.ID == s.ActiveRun) &&
		(!asked || day.Equal(s.startOfDay(s.now())))
	kept, err := s.Store.Kept()
	if err != nil {
		fail(w, err)
		return
	}
	var here []string
	var hours [24]int
	unnamedHere, shown := 0, 0
	several := severalCameras(visits)
	show := feedShowOf(r.URL.Query())
	// list puts a visit on the page unless the filters leave it out.
	list := func(to *[]visitView, e store.EffVisit) {
		if filter.match(e) {
			v := keptTag(s.visitView(e), e, kept)
			v.ShowCamera = several
			*to = append(*to, v)
			shown++
		}
	}
	for _, e := range visits {
		if e.Counted {
			hours[e.Start.In(s.loc()).Hour()]++
		}
		switch {
		case e.NotBird:
			list(&d.NotBirds, e)
			continue
		case e.Species == "":
			d.Unknown++
		case e.Counted:
			d.Counted++
		default:
			d.Waiting++
		}
		list(&d.Visits, e)
		if d.Live && !e.Closed && e.Run == s.ActiveRun {
			if e.Species == "" {
				unnamedHere++
			} else if n := s.name(e.Species); !contains(here, n) {
				here = append(here, n)
			}
		}
	}
	d.ShowCamera = several
	d.Sel = s.selection(r, filter, camera, day.Format(dayFormat), run.ID, visits, shown)
	if show != feedAll {
		d.Sel.Keep = append(d.Sel.Keep, row{"show", show}) // the chip stays when a filter is chosen
	}
	if len(cameras) > 1 {
		d.Sel.Cameras = nil // the buttons above do this
	}
	d.NamesURL = s.namesURL()
	d.Species = s.speciesOf(visits)
	heard, err := s.heardDay(run.ID, camera, day, next)
	if err != nil {
		fail(w, err)
		return
	}
	d.Heard = heard.species
	var heardHours [24]int
	for _, h := range heard.detections {
		if heard.counted[h.Species] {
			d.HeardN++
			heardHours[h.Start.In(s.loc()).Hour()]++
		} else {
			d.Waiting++
		}
	}
	d.Feed, d.TakenOut = s.dayFeed(d.Visits, visits, heard, filter, show, several, pg.Next)
	d.FeedShow, d.FeedChips = show, feedChips(r.URL.Query(), show)
	d.FeedEmpty = feedEmpty(show, d.Sel.Filtered)
	for _, sp := range d.Species {
		t := s.seenTile(sp)
		t.When = "last seen " + sp.lastT.In(s.loc()).Format(clockFmt)
		d.Tiles = append(d.Tiles, t)
	}
	for _, sp := range s.speciesWhere(visits, func(e store.EffVisit) bool { return e.Waiting }) {
		t := s.seenTile(sp)
		t.Waiting, t.BackAfter = true, 0
		t.When = "last seen " + sp.lastT.In(s.loc()).Format(clockFmt)
		d.Tiles = append(d.Tiles, t)
	}
	d.Tiles = s.joinHeard(d.Tiles, d.Heard)
	// The species that counted, seen or heard, for the story of the day and
	// "back after".
	var counted []speciesView
	for i := range d.Tiles {
		t := &d.Tiles[i]
		if t.Seen == 0 {
			t.When = "last heard " + t.lastHeard.In(s.loc()).Format(clockFmt)
		}
		if t.Waiting {
			continue
		}
		d.SpeciesN++
		if t.Seen > 0 {
			d.SeenN++
		}
		if t.Heard > 0 {
			d.HeardSpeciesN++
		}
		last, ok, err := s.Store.LastDetectedBefore(run.ID, t.id, day)
		if err != nil {
			fail(w, err)
			return
		}
		if ok {
			t.BackAfter = stats.BackAfter(last, day, s.loc())
		}
		counted = append(counted, speciesView{id: t.id, Name: t.Name})
	}
	d.Detections = d.Counted + d.HeardN
	d.Listening = s.Sound != nil
	d.ChartTitle = "Visits by hour"
	if d.HeardN > 0 || d.Listening {
		d.ChartTitle = "Seen and heard by hour"
	}
	d.Chart = hourChart(d.ChartTitle+" on "+d.Day, hours, &heardHours)
	d.Chart.shade(s.sunOn(day))
	// The day's story is told across the live runs only, as the summary is.
	if run.ID == "" {
		if d.Highlights, err = s.dayHighlights(day, visits, counted, hours); err != nil {
			fail(w, err)
			return
		}
		if d.Dawn, err = s.dawnCard(day, visits); err != nil {
			fail(w, err)
			return
		}
	}
	// Also when all of them were taken out, so that they can be put back.
	if heard.any {
		d.HeardLink = heardLink(day, run.ID, "")
	}
	if len(here) > 0 {
		d.HereNames = strings.Join(here, ", ")
	}
	if unnamedHere > 0 {
		if d.HereNames != "" {
			d.HereNames += " and "
		}
		d.HereNames += plural(unnamedHere, "bird the program could not name", "birds the program could not name")
	}
	if d.Live && s.Status != nil {
		d.HereLines = s.statusLines()
		if camera != "" {
			d.HereLines = slices.DeleteFunc(d.HereLines, func(l string) bool { return !strings.HasPrefix(l, camera+": ") })
		}
	}
	cards, err := s.checkCards(0)
	if err != nil {
		fail(w, err)
		return
	}
	for _, c := range cards {
		if c.Kind != kindDoubtful {
			d.CheckNew++
		} else {
			d.CheckDoubtful++
		}
	}
	d.Refresh = d.Live && !d.Sel.On // a reload would lose the ticks
	// A reload would cut off a sound that plays: with sounds on the page the
	// page reloads itself only while none does.
	if d.Refresh && feedHasSound(d.Feed) {
		d.Refresh, d.SoftRefresh = false, true
	}
	d.NoCamera = s.noCamera()
	d.NoBoxes = s.noBoxes(d.Next)
	render(w, r, dayTmpl, d)
}

// severalCameras says whether these visits come from more than one camera.
func severalCameras(visits []store.EffVisit) bool {
	for _, e := range visits {
		if e.Camera != visits[0].Camera {
			return true
		}
	}
	return false
}

func contains(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}

// statusLines turns the live figures into "camera: line" lines.
func (s *Server) statusLines() []string {
	raw, err := json.Marshal(s.Status())
	if err != nil {
		return nil
	}
	var st []struct{ Camera, Line string }
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	var out []string
	for _, c := range st {
		if c.Line != "" {
			out = append(out, c.Camera+": "+c.Line)
		}
	}
	return out
}

// ---- one visit ----

type shotView struct {
	Pic, Time, Size    string
	Save               string // the file name it is saved under, on the visit page
	Score, Sharp, Qual string
	First              bool
}

type trackView struct {
	ID            int64
	Name, Verdict string
	Start, Length string
	Hits          int
	MaxScore      string
	Note          string
	Guesses       []string
	Shots         []shotView
}

func (s *Server) trackView(t store.TrackRow) trackView {
	tv := trackView{
		ID: t.ID, Name: s.name(t.Species), Start: t.Start.In(s.loc()).Format("15:04:05"),
		Length: dur(t.End.Sub(t.Start)), Hits: t.Hits, MaxScore: fmt.Sprintf("%.2f", t.MaxScore), Note: t.Note,
	}
	switch {
	case t.Species != "":
		tv.Verdict = "named, " + pct(t.P)
	case len(t.Candidates) > 0 && s.nameMin() > 0 && t.Candidates[0].P >= s.nameMin():
		tv.Verdict = "not named: " + s.name(t.Candidates[0].ID) + " has not been seen clearly here yet"
	case len(t.Candidates) > 0 && t.Candidates[0].P >= s.CouldBeMin:
		tv.Verdict = "not named; could be " + s.name(t.Candidates[0].ID)
	default:
		tv.Verdict = "not named"
	}
	for _, c := range t.Candidates {
		tv.Guesses = append(tv.Guesses, fmt.Sprintf("%s %s", s.name(c.ID), pct(c.P)))
	}
	for i, sh := range t.Shots {
		tv.Shots = append(tv.Shots, shotView{
			Pic: "/media/" + sh.File, Time: sh.Time.In(s.loc()).Format("15:04:05.0"),
			Size:  fmt.Sprintf("%.0f x %.0f px", sh.Box.W(), sh.Box.H()),
			Score: fmt.Sprintf("%.2f", sh.Score), Sharp: fmt.Sprintf("%.1f", sh.Sharp), Qual: fmt.Sprintf("%.2f", sh.Quality),
			First: i == 0,
		})
	}
	return tv
}

type guessView struct {
	ID, Name, P string
}

// guesses lists the other names a visit's sightings gave, best first,
// leaving out skip and anything under 1%.
func (s *Server) guesses(cands []core.Candidate, skip string, n int) []guessView {
	var out []guessView
	for _, c := range cands {
		if c.ID == skip || c.P < 0.01 || len(out) >= n {
			continue
		}
		out = append(out, guessView{ID: c.ID, Name: s.name(c.ID), P: pct(c.P)})
	}
	return out
}

type picView struct{ Pic, Save string }

type visitData struct {
	Page
	Back               string
	V                  visitView
	Run, ID            string
	Big                string
	Clip               string // the video clip's address, "" for none
	Frames, Still      string // its frame times' address, and the start of a saved picture's name
	Pics               []picView
	Guesses            []guessView
	CanRight, HasMark  bool
	MarkText           string
	Tracks             []trackView
	NamesURL           string
	ShowCamera         bool
	StoredName, Stored string
	When               string
	SpeciesLink        string // the page of the visit's species, "" when it has none
	Kept               bool   // the owner keeps it for good
	Heard              string // species heard around the visit, "" for none
	HeardLink          string // the sounds of the visit's day
	CanDelete          bool   // not kept, and not still going on
}

func (s *Server) visit(w http.ResponseWriter, r *http.Request) {
	run, id := r.URL.Query().Get("run"), r.URL.Query().Get("id")
	e, ok, err := s.Store.EffVisitByID(run, id)
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	row, tracks, _, err := s.Store.Visit(run, id)
	if err != nil {
		fail(w, err)
		return
	}
	cands, err := s.Store.CandidatesOf(run, id)
	if err != nil {
		fail(w, err)
		return
	}
	pg, err := s.page(r, "LiferCam", "today")
	if err != nil {
		fail(w, err)
		return
	}
	kept, err := s.Store.Kept()
	if err != nil {
		fail(w, err)
		return
	}
	vv := keptTag(s.visitView(e), e, kept)
	pg.Title = vv.Name + " · LiferCam"
	back := url.Values{"day": {s.startOfDay(e.Start).Format(dayFormat)}}
	dayRun := "" // every live run
	if rn, ok, _ := s.Store.RunByID(run); ok && rn.Mode != "live" {
		back.Set("run", run)
		dayRun = run
	}
	day := s.startOfDay(e.Start)
	sameDay, err := s.Store.EffVisits(dayRun, day, day.AddDate(0, 0, 1))
	if err != nil {
		fail(w, err)
		return
	}
	d := visitData{
		Page: pg, Back: "/?" + back.Encode(), V: vv, Run: run, ID: id, Big: vv.Pic,
		Guesses: s.guesses(cands, e.VisitRow.Species, 5), CanRight: e.VisitRow.Species != "", HasMark: e.Mark != nil,
		NamesURL: s.namesURL(), ShowCamera: severalCameras(sameDay), Stored: e.VisitRow.Species,
		When: e.Start.In(s.loc()).Format(dateFormat) + ", " + vv.Start,
		Clip: mediaURL(row.ClipFile),
		Kept: kept[store.VisitRef{Run: run, ID: id}],
	}
	if row.ClipFile != "" {
		d.Frames, d.Still = clipFramesLink(run, id), s.stillName(e.Species, e.NotBird, e.Start)
	}
	d.CanDelete = !d.Kept && (e.Closed || run != s.ActiveRun)
	if e.Species != "" {
		d.SpeciesLink = speciesLink(e.Species)
	}
	if d.Heard, err = s.heardDuring(e); err != nil {
		fail(w, err)
		return
	}
	d.HeardLink = heardLink(day, "", "")
	if e.VisitRow.Species != "" {
		d.StoredName = s.name(e.VisitRow.Species)
	}
	if e.Mark != nil {
		switch {
		case e.Mark.Verdict == store.VerdictRight:
			d.MarkText = "You said the name is right."
		case e.Mark.Verdict == store.VerdictNotBird:
			d.MarkText = "You said this is not a bird."
		case e.Mark.Verdict == store.VerdictUnclear:
			d.MarkText = "You said the picture is too poor to tell."
		case e.Mark.Species != "":
			d.MarkText = "You said it is a " + s.name(e.Mark.Species) + "."
		default:
			d.MarkText = "You said you do not know what it is."
		}
	}
	type pic struct {
		file, save string
		q          float64
	}
	var pics []pic
	saveName := s.pictureNames(e.Species)
	for _, t := range tracks {
		tv := s.trackView(t)
		for i, sh := range t.Shots {
			tv.Shots[i].Save = saveName(sh.Time)
			pics = append(pics, pic{sh.File, tv.Shots[i].Save, sh.Quality})
		}
		d.Tracks = append(d.Tracks, tv)
	}
	sort.SliceStable(pics, func(i, j int) bool { return pics[i].q > pics[j].q })
	for i, p := range pics {
		if i >= 12 {
			break
		}
		d.Pics = append(d.Pics, picView{mediaURL(p.file), p.save})
	}
	if d.Big == "" && len(d.Pics) > 0 {
		d.Big = d.Pics[0].Pic
	}
	render(w, r, visitTmpl, d)
}

// ---- the owner's actions ----

// guard wraps an action that changes data. It answers only a POST that came
// from this page's own address: a form on another site cannot make the
// browser send an Origin (or Referer) that names this host. From the trusted
// proxy that is the Host line or the name the proxy says the browser used.
func (s *Server) guard(h http.HandlerFunc) http.HandlerFunc {
	return s.guardUpTo(64<<10, h)
}

// guardUpTo is guard for a form of at most limit bytes.
func (s *Server) guardUpTo(limit int64, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			http.Error(w, "LiferCam refused this: it did not come from its own page.", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "LiferCam could not read that form.", http.StatusBadRequest)
			return
		}
		h(w, r)
	}
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		o = r.Header.Get("Referer")
	}
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false // "null" and the like
	}
	return strings.EqualFold(u.Host, r.Host) || forwardedHost(r, u)
}

// safeNext keeps a redirect on this site.
func safeNext(n string) string {
	if n == "" || n[0] != '/' || strings.HasPrefix(n, "//") || strings.ContainsAny(n, "\\\r\n") {
		return "/"
	}
	if u, err := url.Parse(n); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return n
}

func redirectBack(w http.ResponseWriter, r *http.Request) {
	redirect(w, r, r.PostFormValue("next"))
}

// refuse answers a request the owner can fix, in plain words.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	render2(w, r, refuseTmpl, struct {
		Page
		Msg, Back string
	}{Page{Title: "LiferCam", Active: ""}, msg, safeNext(r.PostFormValue("next"))})
}

// target reads the species the owner chose: a guess (a species id), "typed"
// (the typed name), or "unknown". ok is false after the refusal was sent.
func (s *Server) target(w http.ResponseWriter, r *http.Request) (id string, ok bool) {
	switch to := r.PostFormValue("to"); to {
	case "unknown":
		return "", true
	case "typed":
		typed := strings.TrimSpace(r.PostFormValue("typed"))
		if typed == "" {
			s.refuse(w, r, "You chose to type a name but did not type one.")
			return "", false
		}
		id, found := s.lookup(typed)
		if !found {
			s.refuse(w, r, fmt.Sprintf("The program does not know a bird called %q. Pick a name from the list as you type, or choose I do not know.", typed))
			return "", false
		}
		return id, true
	default:
		if !s.known(to) {
			s.refuse(w, r, "That is not a species the program knows.")
			return "", false
		}
		return to, true
	}
}

func (s *Server) storeFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case err == nil:
	case err == store.ErrNoVisit:
		http.NotFound(w, r)
	case err == store.ErrBadInput:
		s.refuse(w, r, "That answer is not one LiferCam can use.")
	default:
		fail(w, err)
	}
}

func (s *Server) visitMark(w http.ResponseWriter, r *http.Request) {
	run, id, verdict := r.PostFormValue("run"), r.PostFormValue("id"), r.PostFormValue("verdict")
	species := ""
	switch verdict {
	case store.VerdictRight, store.VerdictNotBird:
	case store.VerdictRenamed:
		var ok bool
		if species, ok = s.target(w, r); !ok {
			return
		}
	default:
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Store.SetMark(run, id, verdict, species); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectBack(w, r)
}

func (s *Server) visitClear(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.ClearMark(r.PostFormValue("run"), r.PostFormValue("id")); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectBack(w, r)
}

// visitKeep keeps a visit for good, or stops keeping it.
func (s *Server) visitKeep(w http.ResponseWriter, r *http.Request) {
	keep := r.PostFormValue("keep")
	if keep != "yes" && keep != "no" {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Store.SetKept(r.PostFormValue("run"), r.PostFormValue("id"), keep == "yes"); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectBack(w, r)
}

// ---- Check ----

const (
	kindNew       = "new"      // named, and the feeder has no answer for the species
	kindHeard     = "heard"    // heard and not seen, and the feeder has no answer for the species
	kindDoubtful  = "doubtful" // not named: first guess never recorded in the state
	checkPictures = 3
	checkSounds   = 3
)

type cardPic struct{ Src, Link string }

type checkCard struct {
	Kind, Species, Name, Sci string
	Title, Why               string
	Visits                   string
	When, Sure, NextGuess    string
	Pics                     []cardPic
	Sounds                   []heardCard // the best few sounds of a species heard and waiting
	Guesses                  []guessView
	ID                       int
}

// checkCards builds the cards of the Check page: one per species, not per
// visit. A species first heard waits here as one first seen does, with its
// best sounds; one both seen and heard has one card with both. limit 0 means
// all.
func (s *Server) checkCards(limit int) ([]checkCard, error) {
	var cards []checkCard
	named, err := s.Store.WaitingNamed(checkPictures)
	if err != nil {
		return nil, err
	}
	heard, err := s.Store.WaitingHeard(checkSounds)
	if err != nil {
		return nil, err
	}
	heardOf := map[string]store.WaitHeard{}
	for _, h := range heard {
		heardOf[h.Species] = h
	}
	sounds := func(h store.WaitHeard) []heardCard {
		var out []heardCard
		for _, r := range h.Sounds {
			out = append(out, s.heardCard(r, true, "Mon 2 Jan, 3:04 pm", ""))
		}
		return out
	}
	for _, w := range named {
		c := checkCard{
			Kind: kindNew, Species: w.Species, Name: s.name(w.Species), Sci: s.sci(w.Species),
			Title: "New to this feeder", Why: s.name(w.Species) + "?",
			Visits: plural(w.Visits, "visit", "visits"), When: s.spanText(w.First, w.Last), Sure: pct(w.BestP) + " sure at best",
		}
		if h, ok := heardOf[w.Species]; ok {
			delete(heardOf, w.Species)
			c.Visits += ", heard " + timesText(h.Times)
			c.When = s.spanText(minTime(w.First, h.First), maxTime(w.Last, h.Last))
			c.Sounds = sounds(h)
		}
		for _, p := range w.Pictures {
			c.Pics = append(c.Pics, cardPic{mediaURL(p.File), visitLink(p.Ref)})
		}
		if len(w.Pictures) > 0 {
			if cands, err := s.Store.CandidatesOf(w.Pictures[0].Ref.Run, w.Pictures[0].Ref.ID); err == nil {
				c.Guesses = s.guesses(cands, w.Species, 4)
			}
		}
		cards = append(cards, c)
	}
	for _, h := range heard {
		if _, left := heardOf[h.Species]; !left || !s.known(h.Species) {
			continue // on a card of its visits, or a name no answer can be given for
		}
		cards = append(cards, checkCard{
			Kind: kindHeard, Species: h.Species, Name: s.name(h.Species), Sci: s.sci(h.Species),
			Title: "New to this feeder, heard", Why: s.name(h.Species) + "?",
			Visits: "heard " + timesText(h.Times) + ", not seen", When: s.spanText(h.First, h.Last), Sure: pct(h.BestP) + " sure at best",
			Sounds: sounds(h),
		})
	}

	waiting, err := s.Store.WaitingSightings()
	if err != nil {
		return nil, err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return nil, err
	}
	type group struct {
		list []store.Waiting
		best store.Waiting
	}
	groups := map[string]*group{}
	var order []string
	for _, w := range waiting {
		if fe[w.Guess].Answer == store.AnswerNever {
			continue // ruled out already
		}
		g := groups[w.Guess]
		if g == nil {
			g = &group{best: w}
			groups[w.Guess] = g
			order = append(order, w.Guess)
		}
		g.list = append(g.list, w)
		if w.P > g.best.P {
			g.best = w
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return len(groups[order[i]].list) > len(groups[order[j]].list) })
	for _, id := range order {
		g := groups[id]
		first, last := g.list[0].Start, g.list[0].Start
		var pics []cardPic
		for _, w := range g.list {
			if w.Start.Before(first) {
				first = w.Start
			}
			if w.Start.After(last) {
				last = w.Start
			}
		}
		for _, w := range g.list {
			if w.BestFile != "" && len(pics) < checkPictures {
				pics = append(pics, cardPic{mediaURL(w.BestFile), visitLink(w.Ref)})
			}
		}
		c := checkCard{
			Kind: kindDoubtful, Species: id, Name: s.name(id), Sci: s.sci(id),
			Title: "Not named: first guess " + s.name(id), Why: s.name(id) + "?",
			Visits: plural(len(g.list), "visit", "visits"), When: s.spanText(first, last), Sure: pct(g.best.P) + " sure at best",
			Pics: pics, Guesses: s.guesses(g.best.Candidates, id, 4),
		}
		if g.best.Note != "" {
			c.Title = "Not named: " + g.best.Note
		}
		if len(c.Guesses) > 0 {
			c.NextGuess = "next guess " + c.Guesses[0].Name + " " + c.Guesses[0].P
		}
		cards = append(cards, c)
	}
	for i := range cards {
		cards[i].ID = i + 1
		if cards[i].NextGuess == "" && len(cards[i].Guesses) > 0 {
			cards[i].NextGuess = "next guess " + cards[i].Guesses[0].Name + " " + cards[i].Guesses[0].P
		}
	}
	if limit > 0 && len(cards) > limit {
		cards = cards[:limit]
	}
	return cards, nil
}

type checkData struct {
	Page
	Cards    []checkCard
	NamesURL string
	Waiting  string
}

func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Check · LiferCam", "check")
	if err != nil {
		fail(w, err)
		return
	}
	cards, err := s.checkCards(0)
	if err != nil {
		fail(w, err)
		return
	}
	d := checkData{Page: pg, Cards: cards, NamesURL: s.namesURL()}
	if len(cards) > 0 {
		d.Waiting = fmt.Sprintf("%s waiting. Nothing here counts until you answer.", plural(len(cards), "species", "species"))
	}
	render(w, r, checkTmpl, d)
}

func (s *Server) checkYes(w http.ResponseWriter, r *http.Request) {
	species := r.PostFormValue("species")
	if !s.known(species) {
		s.refuse(w, r, "That is not a species the program knows.")
		return
	}
	switch r.PostFormValue("kind") {
	case kindNew, kindHeard:
		s.apply(w, r, store.Op{Kind: store.OpYes, From: species})
	case kindDoubtful:
		s.apply(w, r, store.Op{Kind: store.OpWaiting, From: species, To: species})
	default:
		s.refuse(w, r, "That is not a choice LiferCam knows.")
	}
}

func (s *Server) checkNo(w http.ResponseWriter, r *http.Request) {
	species, kind := r.PostFormValue("species"), r.PostFormValue("kind")
	if !s.known(species) || (kind != kindNew && kind != kindDoubtful && kind != kindHeard) {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	never := r.PostFormValue("never") != ""
	if kind == kindHeard {
		// A sound cannot be given another name: it was not this bird.
		s.apply(w, r, store.Op{Kind: store.OpHeardNo, From: species, Never: never})
		return
	}
	to, ok := s.target(w, r)
	if !ok {
		return
	}
	if to == species {
		s.refuse(w, r, "That is the name the program gave. Choose another, or press Yes.")
		return
	}
	op := store.Op{Kind: store.OpNamed, From: species, To: to, Never: never}
	if kind == kindDoubtful {
		op.Kind = store.OpWaiting
	}
	s.apply(w, r, op)
}

// minTime and maxTime are the earlier and the later of two times.
func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// ---- the feeder list ----

type ruledOutView struct{ ID, Name, Sci, When string }

type listData struct {
	Page
	Q, Sort, Show string
	Species       []tileView
	Shown         int // tiles that match what was asked for
	Total         int // species on the list: answered yes, seen or heard
	Seen          int // of them, species seen
	HeardOnly     int // of them, species heard and not seen
	Waiting       int
	RuledOut      []ruledOutView
	SortLinks     []sortLink
	ShowLinks     []sortLink // All, Seen, Heard
}

type sortLink struct {
	Text, Link string
	Current    bool
}

// The Feeder list's sorts and filters.
const (
	showAll   = ""
	showSeen  = "seen"
	showHeard = "heard"
)

// listLink is the Feeder list's address with a sort, a filter and a search.
func listLink(sortBy, show, q string) string {
	qv := url.Values{"sort": {sortBy}}
	if show != showAll {
		qv.Set("show", show)
	}
	if q != "" {
		qv.Set("q", q)
	}
	return "/list?" + qv.Encode()
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Feeder list · LiferCam", "list")
	if err != nil {
		fail(w, err)
		return
	}
	visits, err := s.Store.EffVisits("", time.Time{}, time.Time{})
	if err != nil {
		fail(w, err)
		return
	}
	all := s.speciesOf(visits)
	// The labels come from the visits already in hand, and the days heard.
	recent := stats.NewRecent(s.now(), s.loc())
	week := newLastDays(s.now(), s.loc())
	for _, e := range visits {
		recent.Watched(e.Start)
		if e.Counted {
			recent.Seen(e.Species, e.Start)
			week.add(e.Species, e.Start)
		}
	}
	since := s.now().AddDate(0, 0, -stats.Window-2)
	if err := s.Store.EachHeardStart(since, time.Time{}, recent.Watched); err != nil {
		fail(w, err)
		return
	}
	if err := s.Store.EachHeard(since, time.Time{}, func(h store.Counted) { recent.Seen(h.Species, h.Start) }); err != nil {
		fail(w, err)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	sortBy, show := r.URL.Query().Get("sort"), r.URL.Query().Get("show")
	if show != showSeen && show != showHeard {
		show = showAll
	}
	d := listData{Page: pg, Q: q, Show: show, Seen: len(all), Waiting: pg.CheckN}
	var tiles []tileView
	for _, sp := range all {
		t := s.seenTile(sp)
		spark := newSparkline(week.seen[sp.id])
		t.Spark = &spark
		tiles = append(tiles, t)
	}
	heard, err := s.Store.HeardIn("", time.Time{}, time.Time{})
	if err != nil {
		fail(w, err)
		return
	}
	// Only what counts is on the list: a species heard and waiting for a yes
	// is on the Check page.
	var heardViews []heardView
	for _, h := range heard {
		if h.Counted {
			heardViews = append(heardViews, s.heardView(h, dateFormat))
		}
	}
	tiles = s.joinHeard(tiles, heardViews)
	d.Total = len(tiles)
	now := s.now()
	for _, t := range tiles {
		t.Regularity = regularityText(recent.Label(t.id))
		if t.HeardOnly {
			d.HeardOnly++
		}
		switch {
		case show == showSeen && t.Seen == 0, show == showHeard && t.Heard == 0:
			continue
		}
		var when []string
		if t.Seen > 0 {
			when = append(when, "seen "+agoText(t.lastSeen, now, s.loc()))
		}
		if t.Heard > 0 {
			when = append(when, "heard "+agoText(t.lastHeard, now, s.loc()))
		}
		if t.When = strings.Join(when, " · "); t.When != "" {
			t.When = "Last " + t.When
		}
		t.Note = "" // "up to 6 at once" is for one day
		t.Find = strings.ToLower(t.Name + " " + t.Sci)
		if t.Hidden = !strings.Contains(t.Find, strings.ToLower(q)); !t.Hidden {
			d.Shown++
		}
		d.Species = append(d.Species, t)
	}
	switch sortBy {
	case "heard":
		sort.SliceStable(d.Species, func(i, j int) bool { return d.Species[i].Heard > d.Species[j].Heard })
	case "newest":
		sort.SliceStable(d.Species, func(i, j int) bool { return d.Species[i].last().After(d.Species[j].last()) })
	case "az":
		sort.SliceStable(d.Species, func(i, j int) bool { return d.Species[i].Name < d.Species[j].Name })
	default:
		sortBy = "visits"
		sort.SliceStable(d.Species, func(i, j int) bool { return d.Species[i].Seen > d.Species[j].Seen })
	}
	d.Sort = sortBy
	for _, o := range [][2]string{{"visits", "Most seen"}, {"heard", "Most heard"}, {"newest", "Latest"}, {"az", "A to Z"}} {
		d.SortLinks = append(d.SortLinks, sortLink{o[1], listLink(o[0], show, q), o[0] == sortBy})
	}
	for _, o := range [][2]string{{showAll, "All"}, {showSeen, "Seen"}, {showHeard, "Heard"}} {
		d.ShowLinks = append(d.ShowLinks, sortLink{o[1], listLink(sortBy, o[0], q), o[0] == show})
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		fail(w, err)
		return
	}
	for _, f := range fe {
		if f.Answer == store.AnswerNever {
			d.RuledOut = append(d.RuledOut, ruledOutView{ID: f.Species, Name: s.name(f.Species), Sci: s.sci(f.Species), When: f.At.In(s.loc()).Format(dateFormat)})
		}
	}
	sort.Slice(d.RuledOut, func(i, j int) bool { return d.RuledOut[i].Name < d.RuledOut[j].Name })
	render(w, r, listTmpl, d)
}

func (s *Server) listUndo(w http.ResponseWriter, r *http.Request) {
	species := r.PostFormValue("species")
	if species == "" {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Store.ClearFeeder(species); err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectBack(w, r)
}

// ---- the bench pages ----

type looseData struct {
	Page
	Back, Day string
	Tracks    []trackView
}

func (s *Server) loose(w http.ResponseWriter, r *http.Request) {
	run, ok, err := s.runParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	day, _, err := s.pickDay(r, run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	tracks, err := s.Store.LooseTracksIn(run.ID, day, day.AddDate(0, 0, 1))
	if err != nil {
		fail(w, err)
		return
	}
	pg, err := s.page(r, "Not counted · LiferCam", "")
	if err != nil {
		fail(w, err)
		return
	}
	d := looseData{Page: pg, Back: dayLink(day, run.ID), Day: day.Format(dateFormat)}
	for _, t := range tracks {
		d.Tracks = append(d.Tracks, s.trackView(t))
	}
	render(w, r, looseTmpl, d)
}

type runView struct {
	Link, ID, Mode, Source, Started, Ended string
	Visits, Tracks                         int
	Active                                 bool
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Store.Runs(200)
	if err != nil {
		fail(w, err)
		return
	}
	var out []runView
	for _, run := range runs {
		c, err := s.Store.Counts(run.ID)
		if err != nil {
			fail(w, err)
			return
		}
		rv := runView{
			Link: "/?" + url.Values{"run": {run.ID}}.Encode(), ID: run.ID, Mode: run.Mode, Source: runSource(run),
			Started: run.Started.In(s.loc()).Format("2 Jan 15:04:05"), Visits: c.Visits, Tracks: c.Tracks,
			Active: run.ID == s.ActiveRun,
		}
		if !run.Ended.IsZero() {
			rv.Ended = run.Ended.In(s.loc()).Format("2 Jan 15:04:05")
		}
		out = append(out, rv)
	}
	pg, err := s.page(r, "Runs · LiferCam", "")
	if err != nil {
		fail(w, err)
		return
	}
	render(w, r, runsTmpl, struct {
		Page
		Runs []runView
	}{pg, out})
}

// inBrackets is what earlier versions stored after a live camera's name: its
// address, with the password hidden but the user name and host not.
var inBrackets = regexp.MustCompile(`\s*\([^)]*\)`)

// runSource is what a run watched, as the Runs page shows it: a live run by
// its cameras' names only.
func runSource(run store.Run) string {
	if run.Mode == "live" {
		return inBrackets.ReplaceAllString(run.Source, "")
	}
	return run.Source
}

// render writes a page, with its addresses under the request's prefix.
func render(w http.ResponseWriter, r *http.Request, t *pageTmpl, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	render2(w, r, t, data)
}

func render2(w http.ResponseWriter, r *http.Request, p *pageTmpl, data any) {
	t, err := p.under(rootOf(r))
	if err == nil {
		err = t.Execute(w, data)
	}
	if err != nil {
		// Too late for a status code; the page is cut short.
		fmt.Fprintf(w, "\n<!-- the page could not be finished: %s -->", template.HTMLEscapeString(err.Error()))
	}
}

// Candidates formats a candidate list for logs: "Northern Cardinal 91%, ...".
func (s *Server) Candidates(c []core.Candidate) string {
	out := ""
	for i, x := range c {
		if i > 0 {
			out += ", "
		}
		out += s.name(x.ID) + " " + pct(x.P)
	}
	return out
}
