package stats

// The start of a day: who was first seen or heard around sunrise, and which of
// a day's visitors comes least.

import (
	"cmp"
	"slices"
	"time"

	"lifercam/internal/store"
)

// The dawn chorus of one day, as the day page shows it: the same window as the
// summary's, so both pages list the same birds.
const (
	DayDawnBefore = DawnBefore
	DayDawnAfter  = DawnAfter
)

// heardAround is when each species was first heard from from to to. A species
// the owner ruled out at the feeder is left out, as on the other pages.
func heardAround(st *store.Store, fe map[string]store.FeederRow, from, to time.Time) (map[string]time.Time, error) {
	heard, err := st.HeardBetween(from, to)
	if err != nil {
		return nil, err
	}
	for id := range heard {
		if fe[id].Answer == store.AnswerNever {
			delete(heard, id)
		}
	}
	return heard, nil
}

// First is the first time a species was noticed in a stretch of time.
type First struct {
	Species string
	At      time.Time
	Heard   bool // heard before it was seen, or only heard
}

// Chorus lists every species seen or heard from from to to, in the order they
// started. visits are the counted visits to look among; one that was still going
// on at from is in, as a stretch of sound is.
func Chorus(st *store.Store, visits []store.Counted, from, to time.Time) ([]First, error) {
	fe, err := st.Feeder()
	if err != nil {
		return nil, err
	}
	heard, err := heardAround(st, fe, from, to)
	if err != nil {
		return nil, err
	}
	first := map[string]First{}
	for id, at := range heard {
		first[id] = First{id, at, true}
	}
	for _, v := range visits {
		if v.Species == "" || v.End.Before(from) || v.Start.After(to) {
			continue
		}
		if f, ok := first[v.Species]; !ok || v.Start.Before(f.At) {
			first[v.Species] = First{v.Species, v.Start, false}
		}
	}
	out := make([]First, 0, len(first))
	for _, f := range first {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b First) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Species, b.Species)) })
	return out, nil
}

// Visitor is how often a species came in the Window days up to some day.
type Visitor struct {
	Species       string
	Seen, Watched int // days
	Regularity    Regularity
}

// Rarest picks, of species, the one seen on the fewest of the days up to that
// of day; of equal ones the last given. It answers nothing (ok false) while too
// few days are watched for a label, and when even that one comes daily.
func Rarest(st *store.Store, species []string, day time.Time, loc *time.Location) (v Visitor, ok bool, err error) {
	if len(species) == 0 {
		return Visitor{}, false, nil
	}
	y, m, d := day.In(loc).Date()
	from, to := windowStart(day), time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	recent := NewRecent(day, loc)
	if err := watchedDays(st, from, to, recent.Watched); err != nil {
		return Visitor{}, false, err
	}
	if err := st.EachCounted("", "", from, to, func(c store.Counted) { recent.Seen(c.Species, c.Start) }); err != nil {
		return Visitor{}, false, err
	}
	if err := st.EachHeard(from, to, func(c store.Counted) { recent.Seen(c.Species, c.Start) }); err != nil {
		return Visitor{}, false, err
	}
	for _, id := range species {
		if n := len(recent.seen[id]); n > 0 && (v.Species == "" || n <= v.Seen) {
			v = Visitor{id, n, len(recent.watched), recent.Label(id)}
		}
	}
	if v.Regularity == NoLabel || v.Regularity == Daily {
		return Visitor{}, false, nil
	}
	return v, true, nil
}
