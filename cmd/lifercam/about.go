package main

// What the species page knows about a bird: the fetcher and the months chart's
// counts.

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lifercam/internal/about"
	"lifercam/internal/birdid"
	"lifercam/internal/config"
	"lifercam/internal/web"
)

// newAbout is the text and photos kept in the data folder. A replay run asks
// nobody for anything, whatever the setting says.
func newAbout(cfg *config.Config, replay bool, log *slog.Logger) *about.Library {
	return about.New(about.Options{Dir: filepath.Join(cfg.Data, "about"), Version: version,
		On: cfg.SpeciesInfo, Never: replay, Log: log})
}

// Chosen is the country and state of the place in use, "", "" for none or for
// a saved counts file.
func (w *where) Chosen() (country, state string) {
	if w == nil {
		return "", ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fromCounts {
		return "", ""
	}
	return w.country, w.state
}

// yearCounts are one area's month tables, held while the area and the pack
// file stay the same.
type yearCounts struct {
	mu             sync.Mutex
	path           string
	country, state string
	changed        time.Time
	tables         [12]*birdid.CountsTable
	area           string
	credit         birdid.PlaceCredit
}

// regionMonths is how the species page reads the place pack. place says where
// the feeder is now.
func regionMonths(path string, place func() (country, state string), log *slog.Logger) func(string) (web.SpeciesMonths, bool) {
	y := &yearCounts{path: path}
	return func(id string) (web.SpeciesMonths, bool) {
		country, state := place()
		if country == "" {
			return web.SpeciesMonths{}, false
		}
		y.mu.Lock()
		defer y.mu.Unlock()
		if err := y.load(country, state); err != nil {
			log.Warn("the counts for the months chart could not be read", "country", country, "state", state, "error", err)
			return web.SpeciesMonths{}, false
		}
		credit := birdid.CreditForLiferCam(y.credit)
		m := web.SpeciesMonths{Area: y.area, Credit: []string{credit.Counts, credit.NotAffiliated}, LicenseURL: credit.LicenseURL}
		any := false
		for i, t := range y.tables {
			if t != nil && t.N > 0 {
				m.Has[i], m.Share[i], any = true, t.Records[id]/t.N, true
				m.Records += t.Records[id]
			}
		}
		return m, any
	}
}

func (y *yearCounts) load(country, state string) error {
	st, err := os.Stat(y.path)
	if err != nil {
		return err
	}
	if country == y.country && state == y.state && st.ModTime().Equal(y.changed) {
		return nil
	}
	pack, err := birdid.OpenPlaces(y.path)
	if err != nil {
		return err
	}
	tables, err := pack.Year(country, state)
	if err != nil {
		return err
	}
	area := areaName(country, state)
	// A state with no table of its own goes by its country's.
	if state != "" && tables == ([12]*birdid.CountsTable{}) {
		if tables, err = pack.Year(country, ""); err != nil {
			return err
		}
		area = areaName(country, "")
	}
	y.country, y.state, y.changed = country, state, st.ModTime()
	y.tables, y.area, y.credit = tables, area, pack.Credit()
	return nil
}

// areaName is the English name of a state, or of a country, or the code.
func areaName(country, state string) string {
	for _, c := range birdid.CoveredCountries {
		if c.Code != country {
			continue
		}
		if state == "" {
			return c.Name
		}
		for _, s := range c.States {
			if s.Code == state {
				return s.Name
			}
		}
	}
	if state != "" {
		return state
	}
	return country
}
