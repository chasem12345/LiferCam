package main

// What the Settings page does with the place.

import (
	"os"

	"lifercam/internal/birdid"
	"lifercam/internal/setup"
)

var _ setup.Place = (*where)(nil)

// openPack opens the place pack once. The caller holds mu.
func (w *where) openPack() (*birdid.Places, error) {
	if w.pack != nil {
		return w.pack, nil
	}
	pack, err := birdid.OpenPlaces(w.cfg.Places)
	if err != nil {
		return nil, err
	}
	w.pack = pack
	return pack, nil
}

// Prepare loads a country and state ("", "" for somewhere else) for the month
// in use, without naming by it yet: commit does that. When it fails nothing has
// changed.
func (w *where) Prepare(country, state string) (commit func(), err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	pn := &placeNow{}
	if country != "" {
		if _, err := w.openPack(); err != nil {
			return nil, err
		}
		month := int(w.clock().Month())
		if w.fixed {
			month = w.month
		}
		if pn, err = w.load(country, state, month, w.log); err != nil {
			return nil, err
		}
	}
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.country, w.state, w.fromCounts = country, state, false
		w.now.Store(pn)
	}, nil
}

// Info is what the Settings page says about the place.
func (w *where) Info() setup.PlaceInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now.Load()
	info := setup.PlaceInfo{CountsFile: w.fromCounts, Month: now.month}
	if now.place != nil {
		info.Species = now.place.Len()
		info.Follows = now.month > 0 && !w.fixed
	}
	pack, err := w.openPack()
	if err == nil {
		// The file may have gone since it was opened.
		_, err = os.Stat(pack.Path())
	}
	if err != nil {
		info.PackMissing = true
	} else {
		info.Areas, info.Credit = pack.Areas(), pack.Credit()
	}
	if w.fromCounts {
		info.Credit = birdid.PlaceDataCredit
	}
	return info
}
