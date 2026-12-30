package web

// The sounds of heard birds: a day's runs with their pictures and players, the
// newest ones on a species' page, and the owner's answers to a wrong one.
//
// The page of a day is by itself (/heard) rather than inside Today, which
// reloads itself while the program runs and would cut a sound off.

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lifercam/internal/store"
)

const (
	// speciesSounds is how many of a species' newest sounds its page shows.
	speciesSounds = 5
	// cleanedKept is how many cleaned-up clips are held in memory, at most
	// about 5 MB. A player asks for one clip in several pieces.
	cleanedKept = 8
)

func (s *Server) heardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /heard", s.heardPage)
	mux.HandleFunc("GET /heard/sound", s.heardSound)
	mux.HandleFunc("POST /heard/notbird", s.guard(s.heardNotBird))
	mux.HandleFunc("POST /heard/putback", s.guard(s.heardPutBack))
	mux.HandleFunc("POST /heard/never", s.guard(s.heardNever))
}

// heardLink is the page of a day's sounds, with one species opened when id is
// not "".
func heardLink(day time.Time, run, id string) string {
	q := url.Values{"day": {day.Format(dayFormat)}}
	if run != "" {
		q.Set("run", run)
	}
	if id == "" {
		return "/heard?" + q.Encode()
	}
	q.Set("id", id)
	return "/heard?" + q.Encode() + "#s-" + id
}

// soundView is one run of sound as a page shows it.
type soundView struct {
	ID                     int64
	Name, When, Sure       string
	Picture                string // "" when there is no recording
	Clean, Raw, Save, Next string
}

func (s *Server) soundView(h store.HeardRun, layout, next string) soundView {
	v := soundView{ID: h.ID, Name: s.name(h.Species), When: h.Start.In(s.loc()).Format(layout), Sure: pct(h.P) + " sure", Next: next}
	if h.SoundFile != "" {
		at := "/heard/sound?n=" + strconv.FormatInt(h.ID, 10)
		v.Picture, v.Clean, v.Raw, v.Save = mediaURL(store.SoundPicture(h.SoundFile)), at, at+"&raw=1", at+"&raw=1&save=1"
	}
	return v
}

type heardGroup struct {
	heardView
	ID    string
	Open  bool
	Runs  []soundView
	Never neverForm
}

// neverForm is the "Never name this here" button.
type neverForm struct{ Species, Name, Next string }

type heardData struct {
	Page
	Day, Back, PrevLink, NextLink string
	Species                       []heardGroup
	Taken                         []soundView // taken out by the owner
}

func (s *Server) heardPage(w http.ResponseWriter, r *http.Request) {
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
	next := day.AddDate(0, 0, 1)
	pg, err := s.page(r, "Heard · LiferCam", "today")
	if err != nil {
		fail(w, err)
		return
	}
	d := heardData{Page: pg, Day: day.Format(dateFormat), Back: dayLink(day, run.ID),
		PrevLink: heardLink(day.AddDate(0, 0, -1), run.ID, ""), NextLink: heardLink(next, run.ID, "")}
	species, err := s.heardOnDay(run.ID, day, next)
	if err != nil {
		fail(w, err)
		return
	}
	runs, err := s.Store.HeardRuns(run.ID, day, next)
	if err != nil {
		fail(w, err)
		return
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		fail(w, err)
		return
	}
	of := map[string][]soundView{}
	for _, h := range runs {
		switch {
		case fe[h.Species].Answer == store.AnswerNever:
		case h.NotBird:
			d.Taken = append(d.Taken, s.soundView(h, clockFmt, pg.Next))
		default:
			of[h.Species] = append(of[h.Species], s.soundView(h, clockFmt, pg.Next))
		}
	}
	open := r.URL.Query().Get("id")
	for _, sp := range species {
		d.Species = append(d.Species, heardGroup{heardView: sp, ID: sp.id, Open: sp.id == open || len(species) == 1,
			Runs: of[sp.id], Never: neverForm{sp.id, sp.Name, pg.Next}})
	}
	render(w, r, heardTmpl, d)
}

// speciesSoundsOf is what a species' page shows of its sounds. Nothing for one
// ruled out at the feeder.
func (s *Server) speciesSoundsOf(id, next string) (runs []soundView, never *neverForm, err error) {
	fe, err := s.Store.Feeder()
	if err != nil || fe[id].Answer == store.AnswerNever {
		return nil, nil, err
	}
	heard, err := s.Store.NewestSounds(id, speciesSounds)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range heard {
		runs = append(runs, s.soundView(h, "Mon 2 Jan 2006, 3:04 pm", next))
	}
	if _, ever, err := s.Store.HeardOf(id); err != nil || !ever || !s.known(id) {
		return runs, nil, err
	}
	return runs, &neverForm{id, s.name(id), next}, nil
}

// ---- the sound itself ----

type cleanCache struct {
	mu    sync.Mutex
	wav   map[string][]byte
	order []string
}

// cleaned is the cleaned-up version of the recording at path. One is made at a
// time, so that a page full of players cannot start a crowd of ffmpegs.
func (s *Server) cleaned(ctx context.Context, path string) ([]byte, error) {
	c := &s.cleans
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.wav[path]; ok {
		return b, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	b, err := s.Clean(ctx, path)
	if err != nil {
		return nil, err
	}
	if c.wav == nil {
		c.wav = map[string][]byte{}
	}
	c.wav[path] = b
	if c.order = append(c.order, path); len(c.order) > cleanedKept {
		delete(c.wav, c.order[0])
		c.order = c.order[1:]
	}
	return b, nil
}

// heardSound serves one run's recording: cleaned up, or with raw as it was
// kept, and with save as a file to keep.
func (s *Server) heardSound(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := strconv.ParseInt(q.Get("n"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h, ok, err := s.Store.HeardByID(n)
	if err != nil {
		fail(w, err)
		return
	}
	if !ok || !strings.HasSuffix(h.SoundFile, ".m4a") {
		http.NotFound(w, r)
		return
	}
	// The root refuses a path that leads out of the picture folder.
	root, err := os.OpenRoot(s.Store.MediaDir())
	if err != nil {
		fail(w, err)
		return
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(h.SoundFile))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if q.Get("save") != "" {
		name := strings.TrimSuffix(s.pictureNames(h.Species)(h.Start), ".jpg") + ".m4a"
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	if q.Get("raw") != "" || s.Clean == nil {
		w.Header().Set("Content-Type", "audio/mp4")
		http.ServeContent(w, r, "", time.Time{}, f)
		return
	}
	b, err := s.cleaned(r.Context(), filepath.Join(s.Store.MediaDir(), filepath.FromSlash(h.SoundFile)))
	if err != nil {
		http.Error(w, "LiferCam could not clean up this sound. Tick Raw sound to hear it as it was.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

// ---- the owner's answers ----

func (s *Server) setNotBird(w http.ResponseWriter, r *http.Request, not bool) (int64, bool) {
	n, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return 0, false
	}
	if err := s.Store.SetNotBird(n, not); err != nil {
		if err == store.ErrNoHeard {
			http.NotFound(w, r)
		} else {
			fail(w, err)
		}
		return 0, false
	}
	return n, true
}

func (s *Server) heardNotBird(w http.ResponseWriter, r *http.Request) {
	if n, ok := s.setNotBird(w, r, true); ok {
		redirectWith(w, r, url.Values{"notheard": {strconv.FormatInt(n, 10)}})
	}
}

func (s *Server) heardPutBack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.setNotBird(w, r, false); ok {
		redirectWith(w, r, url.Values{"putback": {"1"}})
	}
}

// heardNever rules a heard species out at the feeder, for sound and pictures.
// It is undone like an answer on the Check page.
func (s *Server) heardNever(w http.ResponseWriter, r *http.Request) {
	species := r.PostFormValue("species")
	if !s.known(species) {
		s.refuse(w, r, "That is not a species the program knows.")
		return
	}
	s.apply(w, r, store.Op{Kind: store.OpNever, From: species})
}

// heardNotice is the line after a run was taken out or put back.
func (s *Server) heardNotice(q url.Values) (*notice, error) {
	if q.Has("putback") {
		return &notice{Text: "Put back. It counts again."}, nil
	}
	n, err := strconv.ParseInt(q.Get("notheard"), 10, 64)
	if err != nil {
		return nil, nil
	}
	h, ok, err := s.Store.HeardByID(n)
	if err != nil || !ok || !h.NotBird {
		return nil, err
	}
	return &notice{Text: "Taken out: " + s.name(h.Species) + " heard at " + h.Start.In(s.loc()).Format(clockFmt) + " no longer counts.",
		ID: h.ID, Action: "/heard/putback"}, nil
}
