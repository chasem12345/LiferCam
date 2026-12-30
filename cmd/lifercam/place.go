package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/config"
	"lifercam/internal/sound"
)

// where is the place naming is narrowed by. It comes from one of two settings:
//
//   - counts: one saved answer from LiferList, for one place and one month. The
//     bench's way; the month never changes.
//   - country (and state) with the place pack: the tables of every covered area
//     and month in one file. The month then follows the clock, so a box that
//     runs from December into January names by January's birds without a
//     restart.
//
// With neither there is no place and every species (or the species setting's
// list) may be named. A nil *where is that case too. A live run can change the
// place while it runs (Prepare), from the Settings page.
type where struct {
	cfg     *config.Config
	labels  *birdid.Labels
	species []string
	names   *birdid.Names
	now     atomic.Pointer[placeNow]

	// mu guards what follows: the month turns and the place is changed from the
	// page while cameras read now.
	mu             sync.Mutex
	pack           *birdid.Places // nil until it is needed
	country, state string         // the place in use from the pack
	fromCounts     bool           // a saved counts answer is in use
	fixed          bool           // the month does not follow the clock
	month          int            // the month the program started with
	clock          func() time.Time
	log            *slog.Logger
}

// placeNow is the place in use and what it was made from.
type placeNow struct {
	place *birdid.Place // nil when the answer had no usable species list
	month int           // 0 with the counts setting
	note  string        // for the log and the run's settings
}

// newWhere is a place with nothing chosen yet.
func newWhere(cfg *config.Config, labels *birdid.Labels, species []string, names *birdid.Names, month int, fixed bool) *where {
	w := &where{cfg: cfg, labels: labels, species: species, names: names, fixed: fixed, month: month, clock: time.Now, log: slog.Default()}
	w.now.Store(&placeNow{})
	return w
}

// openWhere reads the place for month from the settings. month is ignored with
// the counts setting. fixed keeps that month for the whole run.
func openWhere(cfg *config.Config, labels *birdid.Labels, species []string, names *birdid.Names, month int, fixed bool, log *slog.Logger) (*where, error) {
	w := newWhere(cfg, labels, species, names, month, fixed)
	w.log = log
	switch {
	case cfg.Counts != "":
		if cfg.Country != "" {
			log.Warn("the counts setting is used; the country and state settings are ignored")
		}
		counts, err := birdid.ReadCounts(cfg.Counts)
		if err != nil {
			return nil, err
		}
		pn, err := w.make(counts, 0, filepath.Base(cfg.Counts), log)
		if err != nil {
			return nil, err
		}
		w.fromCounts = true
		w.now.Store(pn)
	case cfg.Country != "":
		pack, err := birdid.OpenPlaces(cfg.Places)
		if err != nil {
			return nil, fmt.Errorf("the country setting needs the place pack: %w", err)
		}
		w.pack = pack
		w.country, w.state = cfg.Country, cfg.State
		pn, err := w.load(w.country, w.state, month, log)
		if err != nil {
			return nil, err
		}
		w.now.Store(pn)
	default:
		return nil, nil
	}
	return w, nil
}

// load reads one month of a place from the pack.
func (w *where) load(country, state string, month int, log *slog.Logger) (*placeNow, error) {
	counts, err := w.pack.Counts(country, state, month)
	if err != nil {
		if errors.Is(err, birdid.ErrNotInPack) {
			return nil, fmt.Errorf("the country and state settings: %w", err)
		}
		return nil, err
	}
	return w.make(counts, month, filepath.Base(w.cfg.Places), log)
}

// make turns a counts answer into the place to name with.
func (w *where) make(counts *birdid.Counts, month int, from string, log *slog.Logger) (*placeNow, error) {
	p, err := birdid.NewPlace(w.labels, counts, w.species, w.names)
	if err != nil {
		return nil, err
	}
	pn := &placeNow{month: month}
	if p.Active() {
		pn.place = p
		pn.note = fmt.Sprintf("%d species, %s, from %s", p.Len(), counts.Describe(), from)
		if w.cfg.Species != "" {
			pn.note += " and " + filepath.Base(w.cfg.Species)
		}
	} else {
		log.Warn("the place has no usable species list; naming goes by the species setting alone", "from", from, "ids", len(counts.List))
	}
	log.Info("place", "from", from, "place", counts.Describe(), "allowed", p.Len(), "weighted", p.Weighted, "detail", p.Describe())
	return pn, nil
}

// Place is the place to name with now, nil for none.
func (w *where) Place() *birdid.Place {
	if w == nil {
		return nil
	}
	return w.now.Load().place
}

// HeardHere says whether a species can be heard here at all, by the place in
// use now. A species with no record in the state is left out: there is no
// waiting for a yes with a sound. With a country and no state (or no table for
// the state) the country's list decides. With no place nothing is left out.
func (w *where) HeardHere(id string) bool {
	return sound.HeardHere(w.Place(), id)
}

// HeardFloor is how sure the sound model must be of a species here this
// month: more than usual for a bird that is rare in the state in this month
// (sound.RareFloor). Without a table for the state and month it is the usual
// floor for every species.
func (w *where) HeardFloor(id string) float64 {
	return sound.HeardFloor(w.Place(), id)
}

// Unlikely says whether a species must be heard twice here this month before
// it counts (sound.Unlikely).
func (w *where) Unlikely(id string) bool {
	return sound.Unlikely(w.Place(), id)
}

// Note says what the place is, "" for none.
func (w *where) Note() string {
	if w == nil {
		return ""
	}
	return w.now.Load().note
}

// Month is the month of the place in use, 0 when it has none of its own.
func (w *where) Month() int {
	if w == nil {
		return 0
	}
	return w.now.Load().month
}

// Credit is the credit text for the counts in use, "" for none.
func (w *where) Credit() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.fromCounts:
		return birdid.PlaceDataCredit.Text()
	case w.pack != nil && w.country != "":
		return w.pack.Credit().Text()
	}
	return ""
}

// turn moves to month if the place is not there yet. A month that cannot be
// loaded leaves the old one in use: naming by last month's birds is better
// than stopping.
func (w *where) turn(month int, log *slog.Logger) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fixed || w.fromCounts || w.pack == nil || w.country == "" || w.now.Load().month == month {
		return
	}
	pn, err := w.load(w.country, w.state, month, log)
	if err != nil {
		log.Error("the new month's place could not be loaded; the old one stays in use", "month", month, "error", err)
		return
	}
	w.now.Store(pn)
	log.Info("the month changed; naming goes by the new month's birds", "month", month)
}

// follow keeps the place on the clock's month until ctx ends.
func (w *where) follow(ctx context.Context, clock func() time.Time, every time.Duration, log *slog.Logger) {
	if w == nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.turn(int(clock().Month()), log)
		}
	}
}
