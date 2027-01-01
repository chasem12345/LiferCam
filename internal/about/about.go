// Package about holds what LiferCam knows about a species beyond its own
// visits: a short text and the start of some sections from Wikipedia, and reference photos from iNaturalist,
// fetched once and kept on the box, and a small table of diet, habitat and
// migration packed inside (traits.go).
//
// This is the one place the program talks to the internet about birds, so it
// does it sparingly: only when a species page is opened, only while the setting
// is on, one request at a time, and only the species' name is sent. See
// docs/species-info.md.
//
// What is kept, under <data>/about/<species id>/: about.json and the photos it
// names. Removing the folder forgets it.
package about

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"lifercam/internal/birdid"
)

const (
	// refreshAfter is the least time before something fetched is asked again.
	refreshAfter = 90 * 24 * time.Hour
	// retryAfter is how long a failure is remembered.
	retryAfter = 24 * time.Hour
	// queueMax is how many species may wait to be fetched. A page opened when
	// the queue is full asks again the next time.
	queueMax = 16

	fileName = "about.json"
)

// Source is what is remembered of one site's answer for one species.
type Source struct {
	// Checked is when the site last answered, "not found" included.
	Checked time.Time `json:"checked,omitzero"`
	// Failed is when it last could not be asked; zero after an answer.
	Failed  time.Time `json:"failed,omitzero"`
	Problem string    `json:"problem,omitempty"` // why nothing is held
}

// Due says whether the site should be asked now.
func (s Source) Due(now time.Time) bool {
	if !s.Failed.IsZero() {
		return now.Sub(s.Failed) >= retryAfter
	}
	return s.Checked.IsZero() || now.Sub(s.Checked) >= refreshAfter
}

// Article is the opening of a species' Wikipedia article, as plain text.
type Article struct {
	Source
	Title     string `json:"title,omitempty"`
	URL       string `json:"url,omitempty"` // the article
	Text      string `json:"text,omitempty"`
	Shortened bool   `json:"shortened,omitempty"` // cut to fit
	Revision  string `json:"revision,omitempty"`
	Changed   string `json:"changed,omitempty"` // when that revision was made
	ETag      string `json:"etag,omitempty"`
	License   string `json:"license,omitempty"`
}

// Photo is one reference photo, kept as the file beside about.json.
type Photo struct {
	ID          int64  `json:"id"` // iNaturalist's photo number
	File        string `json:"file"`
	License     string `json:"license"` // iNaturalist's code: cc0, cc-by, cc-by-sa
	Attribution string `json:"attribution"`
	PageURL     string `json:"pageUrl"` // the photo at iNaturalist
	FileURL     string `json:"fileUrl"` // where the file came from
}

// Photos is what iNaturalist gave for a species.
type Photos struct {
	Source
	TaxonID  int64   `json:"taxonId,omitempty"`
	TaxonURL string  `json:"taxonUrl,omitempty"`
	Photos   []Photo `json:"photos,omitempty"`
	// Refused counts the photos passed over, by why.
	Refused map[string]int `json:"refused,omitempty"`
	// Way is the photoSearch that was in use when iNaturalist last answered.
	Way int `json:"way,omitempty"`
}

// photoSearch is the version of the way photos are looked for. Raise it when
// that way can find more than before: what was fetched an older way and has
// fewer than maxPhotos is then due once. 2 added observations' photos.
const photoSearch = 2

// Due says whether iNaturalist should be asked now. A failure is remembered
// for as long as any other.
func (p Photos) Due(now time.Time) bool {
	if p.Failed.IsZero() && p.Way < photoSearch && len(p.Photos) < maxPhotos {
		return true
	}
	return p.Source.Due(now)
}

// Entry is everything fetched about one species.
type Entry struct {
	Species    string   `json:"species"`
	Scientific string   `json:"scientific"`
	Common     string   `json:"common"`
	Wikipedia  Article  `json:"wikipedia"`
	Sections   Sections `json:"sections,omitzero"`
	INat       Photos   `json:"inaturalist"`
}

// Options are what New needs.
type Options struct {
	// Dir is where things are kept: <data>/about.
	Dir string
	// Version goes into the User-Agent.
	Version string
	// Never stops every request for good: a replay run.
	Never bool
	// On is the setting at the start.
	On bool
	// Transport carries the requests (nil = the usual one).
	Transport http.RoundTripper
	// Now and Sleep are the clock (nil = the real one).
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
	Log   *slog.Logger
}

type job struct{ id, sci, common string }

// Library reads what is kept and fetches what is missing.
type Library struct {
	o   Options
	web *fetcher

	ctx    context.Context
	cancel context.CancelFunc
	queue  chan job
	wg     sync.WaitGroup

	mu      sync.Mutex
	on      bool
	waiting map[string]bool // queued or being fetched
	started bool
	closed  bool
}

// New makes a library. Nothing is fetched until Want asks.
func New(o Options) *Library {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	l := &Library{o: o, on: o.On, waiting: map[string]bool{}, queue: make(chan job, queueMax)}
	l.ctx, l.cancel = context.WithCancel(context.Background())
	l.web = newFetcher(o, l.Fetching)
	return l
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// SetOn turns fetching on or off. Off means no request leaves from now on.
func (l *Library) SetOn(on bool) {
	l.mu.Lock()
	l.on = on
	l.mu.Unlock()
}

// Fetching says whether requests may be made.
func (l *Library) Fetching() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.on && !l.o.Never && !l.closed
}

// Close stops fetching and waits for the request in hand.
func (l *Library) Close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.cancel()
	l.wg.Wait()
}

// Want asks for a species to be fetched, if anything about it is due. It
// returns at once; true says the species is waiting to be fetched or is being
// fetched now.
func (l *Library) Want(id, sci, common string) bool {
	if !birdid.ValidBirdID(id) || !folderName(id) || strings.TrimSpace(sci) == "" || !l.Fetching() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false
	}
	if l.waiting[id] {
		return true
	}
	e, _ := l.Get(id)
	now := l.o.Now()
	if !e.Wikipedia.Due(now) && !e.Sections.due(e.Wikipedia, now) && !e.INat.Due(now) {
		return false
	}
	select {
	case l.queue <- job{id, sci, common}:
	default:
		return false
	}
	l.waiting[id] = true
	if !l.started {
		l.started = true
		l.wg.Add(1)
		go l.work()
	}
	return true
}

// work fetches one species after another, so there is never more than one
// request on its way.
func (l *Library) work() {
	defer l.wg.Done()
	for {
		select {
		case <-l.ctx.Done():
			return
		case j := <-l.queue:
			if err := l.fetch(l.ctx, j); err != nil {
				l.o.Log.Warn("what was fetched about a bird could not be kept", "species", j.sci, "error", err)
			}
			l.mu.Lock()
			delete(l.waiting, j.id)
			l.mu.Unlock()
		}
	}
}

// fetch asks each site that is due about one species and saves each answer as
// it comes, so the text can be read while the photos are still on their way.
// The error is one of saving.
func (l *Library) fetch(ctx context.Context, j job) error {
	e, _ := l.Get(j.id)
	e.Species, e.Scientific, e.Common = j.id, j.sci, j.common
	root, err := l.folder(j.id)
	if err != nil {
		return err
	}
	defer root.Close()
	if e.Wikipedia.Due(l.o.Now()) {
		a, err := l.web.article(ctx, j.sci, j.common, e.Wikipedia)
		switch {
		case skipped(err):
		case err != nil:
			// What was held stays; only the failure is noted.
			e.Wikipedia.Failed, e.Wikipedia.Problem = l.o.Now(), err.Error()
			l.o.Log.Info("Wikipedia could not be asked about a bird", "species", j.sci, "why", err)
		default:
			a.Checked = l.o.Now()
			e.Wikipedia = a
		}
		if err := save(root, e); err != nil {
			return err
		}
	}
	if e.Sections.due(e.Wikipedia, l.o.Now()) {
		list, err := l.web.articleSections(ctx, e.Wikipedia)
		switch {
		case skipped(err):
		case err != nil:
			// What was held of this article stays.
			if e.Sections.Article != e.Wikipedia.URL {
				e.Sections = Sections{Article: e.Wikipedia.URL}
			}
			e.Sections.Failed, e.Sections.Problem = l.o.Now(), err.Error()
			l.o.Log.Info("Wikipedia could not be asked about a bird", "species", j.sci, "why", err)
		default:
			e.Sections = Sections{Source: Source{Checked: l.o.Now()}, Article: e.Wikipedia.URL, List: list}
		}
		if err := save(root, e); err != nil {
			return err
		}
	}
	if e.INat.Due(l.o.Now()) {
		p, err := l.web.photos(ctx, j.sci, root)
		switch {
		case skipped(err):
		case err != nil:
			l.o.Log.Info("iNaturalist could not be asked about a bird", "species", j.sci, "why", err)
			// The species' own photos may have come before the failure. They
			// are kept when that is more than was held.
			held, got := e.INat.Photos, p.Photos
			if len(got) > len(held) {
				p.Checked, p.Failed, p.Problem = l.o.Now(), l.o.Now(), err.Error()
				e.INat = p
				held, got = got, held
			} else {
				e.INat.Failed, e.INat.Problem = l.o.Now(), err.Error()
			}
			if err := save(root, e); err != nil {
				return err
			}
			removeOld(root, got, held)
			return nil
		default:
			p.Checked, p.Way = l.o.Now(), photoSearch
			old := e.INat.Photos
			e.INat = p
			if err := save(root, e); err != nil {
				return err
			}
			removeOld(root, old, p.Photos)
			return nil
		}
		if err := save(root, e); err != nil {
			return err
		}
	}
	return nil
}

// folderName says an id can be one folder's name (ValidBirdID allows dots).
func folderName(id string) bool { return id != "." && id != ".." }

// folder opens a species' folder, making it if it is not there. Everything in
// it is reached through the returned Root, which cannot leave it.
func (l *Library) folder(id string) (*os.Root, error) {
	if err := os.MkdirAll(l.o.Dir, 0o755); err != nil {
		return nil, err
	}
	top, err := os.OpenRoot(l.o.Dir)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	if err := top.Mkdir(id, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return top.OpenRoot(id)
}

// writeFile puts a whole file in place, or nothing.
func writeFile(root *os.Root, name string, data []byte) error {
	tmp := name + ".new"
	if err := root.WriteFile(tmp, data, 0o644); err != nil {
		root.Remove(tmp) //nolint:errcheck // it may not be there
		return err
	}
	return root.Rename(tmp, name)
}

func save(root *os.Root, e Entry) error {
	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(root, fileName, append(raw, '\n'))
}

// removeOld deletes the photo files an earlier fetch left that are not wanted
// any more.
func removeOld(root *os.Root, old, now []Photo) {
	keep := map[string]bool{}
	for _, p := range now {
		keep[p.File] = true
	}
	for _, p := range old {
		if !keep[p.File] && photoFile(p.File) {
			root.Remove(p.File) //nolint:errcheck // it may have been removed by hand
		}
	}
}

// photoFile says a name is one a photo is saved under.
func photoFile(name string) bool {
	ext := path.Ext(name)
	n, found := strings.CutPrefix(strings.TrimSuffix(name, ext), "photo-")
	if !found || n == "" || (ext != ".jpg" && ext != ".png") {
		return false
	}
	return strings.Trim(n, "0123456789") == ""
}

// Get is what is kept about a species. ok is false when nothing is. Whatever
// the file says, only addresses at the two sites and photos under an allowed
// licence come out.
func (l *Library) Get(id string) (e Entry, ok bool) {
	if !birdid.ValidBirdID(id) || !folderName(id) {
		return Entry{}, false
	}
	root, err := os.OpenRoot(l.o.Dir)
	if err != nil {
		return Entry{}, false
	}
	defer root.Close()
	raw, err := root.ReadFile(id + "/" + fileName)
	if err != nil || json.Unmarshal(raw, &e) != nil {
		return Entry{}, false
	}
	if !httpsAt(e.Wikipedia.URL, wikipediaHost) {
		e.Wikipedia.URL, e.Wikipedia.Text = "", "" // text is never shown without its link
	}
	if e.Sections.Article != e.Wikipedia.URL || e.Wikipedia.Text == "" {
		e.Sections.List = nil // nor a section without its own article's
	}
	var photos []Photo
	for _, p := range e.INat.Photos {
		if _, open := Licence(p.License); open && photoFile(p.File) && httpsAt(p.PageURL, inatPageHost) {
			photos = append(photos, p)
		}
	}
	e.INat.Photos = photos
	return e, true
}

// PhotoData is the file of one kept photo, by its iNaturalist number, with its
// content type.
func (l *Library) PhotoData(id string, photo int64) (data []byte, contentType string, ok bool) {
	e, ok := l.Get(id)
	if !ok {
		return nil, "", false
	}
	for _, p := range e.INat.Photos {
		if p.ID != photo {
			continue
		}
		root, err := os.OpenRoot(l.o.Dir)
		if err != nil {
			return nil, "", false
		}
		defer root.Close()
		data, err := root.ReadFile(id + "/" + p.File)
		if err != nil {
			return nil, "", false
		}
		if path.Ext(p.File) == ".png" {
			return data, "image/png", true
		}
		return data, "image/jpeg", true
	}
	return nil, "", false
}
