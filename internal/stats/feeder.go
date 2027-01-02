package stats

import (
	"time"

	"lifercam/internal/store"
)

// Feeder is the figures of every species on the feeder list at once, read in
// one pass.
type Feeder struct {
	// Species has each species with a counted visit: the same figures Load gives
	// for it, the days it was heard included.
	Species map[string]Figures
	// Newest is the newest visit that has closed and has a name, counted or not;
	// its Species is "" when there is none.
	Newest store.Seen
}

// LoadFeeder returns the figures across the live runs as of now.
func LoadFeeder(st *store.Store, now time.Time, loc *time.Location) (Feeder, error) {
	f := Feeder{Species: map[string]Figures{}}
	all := NewRecent(now, loc) // the days watched, shared by every species
	from := windowStart(now)
	tallies := map[string]*Tally{}
	err := st.EachSeen(func(v store.Seen) {
		if !v.Start.Before(from) {
			all.Watched(v.Start)
		}
		if v.Species != "" && v.Closed && (f.Newest.Species == "" || v.Start.After(f.Newest.Start)) {
			f.Newest = v
		}
		if !v.IsCounted {
			return
		}
		t := tallies[v.Species]
		if t == nil {
			t = NewTally(now, loc)
			tallies[v.Species] = t
		}
		t.Count(v.Start, v.End)
	})
	if err != nil {
		return Feeder{}, err
	}
	// The days heard count for the species seen, as on their pages. A species
	// only heard has no entry: Species stays the species with a visit.
	if err := st.EachHeardStart(from, time.Time{}, all.Watched); err != nil {
		return Feeder{}, err
	}
	err = st.EachHeard(time.Time{}, time.Time{}, func(h store.Counted) {
		if t := tallies[h.Species]; t != nil {
			t.Heard(h.Start)
		}
	})
	if err != nil {
		return Feeder{}, err
	}
	for id, t := range tallies {
		t.recent.watched = all.watched
		f.Species[id] = t.Figures()
	}
	return f, nil
}
