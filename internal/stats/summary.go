package stats

// The figures of a summary: any run of days, across the live runs. They rest on
// the same counting rule as the day and species pages, so the numbers agree.

import (
	"cmp"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"lifercam/internal/store"
	"lifercam/internal/sun"
)

const (
	// DawnBefore and DawnAfter bound the dawn chorus around sunrise.
	DawnBefore = 45 * time.Minute
	DawnAfter  = 90 * time.Minute
)

// Where is a place the sun is worked out for, in degrees north and east.
type Where struct{ Lat, Lon float64 }

// Totals are the headline numbers of some days. A detection heard counts as a
// visit does: when its species is answered yes (store, heard.go).
type Totals struct {
	Visits  int // counted visits
	Heard   int // counted detections heard
	Species int // species with a counted visit or detection heard
	Watched int // days with a visit or a detection heard of any kind
}

// Detections are the counted visits and detections heard together.
func (t Totals) Detections() int { return t.Visits + t.Heard }

// Arrival is a species and a day.
type Arrival struct {
	Species string
	Day     time.Time
	Heard   bool // heard on that day before it was first seen, or not seen
}

// Return is a species seen or heard again after Away days.
type Return struct {
	Arrival
	Away int
}

// Moment is one counted visit set against that day's sunrise or sunset.
type Moment struct {
	Species string
	At      time.Time
	// Offset is how long after the sunrise or sunset the visit started;
	// negative is before it. Both are taken to the minute, as they are shown.
	Offset time.Duration
}

// After is how long after the sun's event at is, both as the page shows them:
// the time of day cut to the minute, the event already rounded (SunOn).
func After(at, event time.Time) time.Duration { return at.Truncate(time.Minute).Sub(event) }

// SpeciesDays is one species over the days asked about.
type SpeciesDays struct {
	Species      string
	Visits, Days int       // Days: seen or heard
	Heard        int       // counted detections heard
	First, Last  time.Time // the first start and the latest end, seen or heard
}

// Dawn is one species around sunrise.
type Dawn struct {
	Species  string
	Mornings int // how many mornings it was heard
	// First is when it was first heard, set when one day is asked about.
	First time.Time
	// Offset is the middle one, over its mornings, of how long after sunrise it
	// was first heard; negative is before.
	Offset time.Duration
}

// Summary is what happened over some days.
type Summary struct {
	From, To time.Time // the first and the last day, at midnight
	Days     int       // calendar days, both included

	Totals
	Waiting      int // named visits still waiting for the owner's yes
	HeardWaiting int // detections heard still waiting for the owner's yes
	// Before is the same number of days just before; nil when nothing at all
	// was recorded then.
	Before *Totals

	New        []Arrival // species counted for the first time ever, seen or heard, by day
	Table      []SpeciesDays
	Hours      [24]int // counted visits by the hour they started
	Daily      []Count // counted visits, one for every day, oldest first
	HeardHours [24]int // counted detections heard by the hour they started
	HeardDaily []Count // counted detections heard, one for every day, as Daily

	// Highlights. Busiest is the day with the most visits, set only when two or
	// more days have visits. Most are the species with the most visits. Back are
	// those seen or heard again after BackAfterDays or more, longest gap first.
	// Once are those seen or heard on one day only, set only when three or more
	// days have visits.
	Busiest  Count
	Most     []string
	MostN    int
	Back     []Return
	Once     []string
	Earliest *Moment // against sunrise; nil without a place or a visit
	Latest   *Moment // against sunset

	// Sunrise and sunset of the first and last day; nil without a place.
	SunFirst, SunLast *sun.Day

	Listened bool // some bird was heard in these days
	Mornings int  // mornings with a bird heard around sunrise
	// NotYet says a morning was left out because it has not come; NoRise that
	// one was because the sun does not rise or set.
	NotYet, NoRise bool
	Dawn           []Dawn
}

// SunOn is the sun on the day of t where w is, sunrise and sunset rounded to
// the minute.
func (w Where) SunOn(t time.Time, loc *time.Location) sun.Day {
	y, m, d := t.In(loc).Date()
	day := sun.On(time.Date(y, m, d, 12, 0, 0, 0, loc), w.Lat, w.Lon)
	day.Rise, day.Set = day.Rise.Round(time.Minute), day.Set.Round(time.Minute)
	return day
}

type tallyDays struct {
	visits, heard int
	days          []bool // seen or heard
	seenDays      []bool
	first, last   time.Time
}

func (t *tallyDays) span(a, b time.Time) {
	if t.first.IsZero() || a.Before(t.first) {
		t.first = a
	}
	if b.After(t.last) {
		t.last = b
	}
}

type edge struct {
	species string
	at      time.Time
}

func earlier(a, b edge) bool {
	return b.at.IsZero() || a.at.Before(b.at) || a.at.Equal(b.at) && a.species < b.species
}

func later(a, b edge) bool {
	return b.at.IsZero() || a.at.After(b.at) || a.at.Equal(b.at) && a.species < b.species
}

// LoadSummary works out the summary of the days from that of from to that of
// to, both included. now is used to leave out mornings that have not come;
// where may be nil.
func LoadSummary(st *store.Store, from, to, now time.Time, loc *time.Location, where *Where) (Summary, error) {
	y, m, d := from.In(loc).Date()
	n := daysBetween(date(from, loc), date(to, loc)) + 1
	if n < 1 {
		n = 1
	}
	// starts holds the midnight of every day and of the day after the last.
	starts := make([]time.Time, n+1)
	for i := range starts {
		starts[i] = time.Date(y, m, d+i, 0, 0, 0, 0, loc)
	}
	start, end := starts[0], starts[n]
	s := Summary{From: start, To: starts[n-1], Days: n, Daily: make([]Count, n), HeardDaily: make([]Count, n)}
	for i := range s.Daily {
		s.Daily[i].Start = starts[i]
		s.HeardDaily[i].Start = starts[i]
	}
	dayOf := func(at time.Time) int { return sort.Search(n, func(i int) bool { return starts[i+1].After(at) }) }

	// The days asked about, the history before them and the days just before are
	// readings that need nothing from each other, so they are made side by side;
	// a year is then done in the time of the longest.
	species := map[string]*tallyDays{}
	tally := func(id string) *tallyDays {
		t := species[id]
		if t == nil {
			t = &tallyDays{days: make([]bool, n), seenDays: make([]bool, n)}
			species[id] = t
		}
		return t
	}
	var mu sync.Mutex // the two readings of these days share species and watched
	watched := make([]bool, n)
	firsts, lasts := make([]edge, n), make([]edge, n)
	prevStart := time.Date(y, m, d-n, 0, 0, 0, 0, loc)
	var history, previous, heardHistory, heardPrevious map[string]store.Span
	prevWatched := map[time.Time]bool{}
	var prevMu sync.Mutex
	err := together(
		func() error {
			return st.EachVisitIn(start, end, func(v store.Counted, counted bool) {
				i := dayOf(v.Start)
				if i >= n {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				watched[i] = true
				if !counted {
					if v.Species != "" {
						s.Waiting++
					}
					return
				}
				t := tally(v.Species)
				t.visits++
				t.days[i], t.seenDays[i] = true, true
				t.span(v.Start, v.End)
				s.Visits++
				s.Daily[i].Visits++
				s.Hours[v.Start.In(loc).Hour()]++
				e := edge{v.Species, v.Start}
				if earlier(e, firsts[i]) {
					firsts[i] = e
				}
				if later(e, lasts[i]) {
					lasts[i] = e
				}
			})
		},
		func() error {
			err := st.EachHeardStart(start, end, func(at time.Time) {
				if i := dayOf(at); i < n {
					mu.Lock()
					watched[i] = true
					mu.Unlock()
				}
			})
			if err != nil {
				return err
			}
			heard, err := st.HeardIn("", start, end)
			if err != nil {
				return err
			}
			for _, h := range heard {
				if !h.Counted {
					s.HeardWaiting += h.Times
				}
			}
			return st.EachHeard(start, end, func(h store.Counted) {
				i := dayOf(h.Start)
				if i >= n {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				t := tally(h.Species)
				t.heard++
				t.days[i] = true
				t.span(h.Start, h.End)
				s.Heard++
				s.HeardDaily[i].Visits++
				s.HeardHours[h.Start.In(loc).Hour()]++
			})
		},
		func() (err error) {
			history, previous, err = st.CountedSpans(prevStart, start)
			return err
		},
		func() (err error) {
			heardHistory, heardPrevious, err = st.HeardSpans(prevStart, start)
			return err
		},
		func() error {
			mark := func(at time.Time) {
				prevMu.Lock()
				prevWatched[date(at, loc)] = true
				prevMu.Unlock()
			}
			if err := st.EachWatched(prevStart, start, mark); err != nil {
				return err
			}
			return st.EachHeardStart(prevStart, start, mark)
		},
	)
	if err != nil {
		return Summary{}, err
	}
	s.Species = len(species)
	for _, w := range watched {
		if w {
			s.Watched++
		}
	}
	s.species(species, history, heardHistory, starts, loc)
	if len(prevWatched) > 0 {
		s.Before = &Totals{Watched: len(prevWatched)}
		both := map[string]bool{}
		for id, sp := range previous {
			s.Before.Visits += sp.Visits
			both[id] = true
		}
		for id, sp := range heardPrevious {
			s.Before.Heard += sp.Visits
			both[id] = true
		}
		s.Before.Species = len(both)
	}

	withVisits := 0
	for _, c := range s.Daily {
		if c.Visits == 0 {
			continue
		}
		withVisits++
		if c.Visits > s.Busiest.Visits {
			s.Busiest = c
		}
	}
	if withVisits < 2 {
		s.Busiest = Count{}
	}
	if withVisits >= 3 {
		for _, r := range s.Table {
			if r.Days == 1 {
				s.Once = append(s.Once, r.Species)
			}
		}
	}

	if where != nil {
		first, last := where.SunOn(starts[0], loc), where.SunOn(starts[n-1], loc)
		s.SunFirst, s.SunLast = &first, &last
		for i := range firsts {
			if firsts[i].at.IsZero() {
				continue
			}
			day := where.SunOn(starts[i], loc)
			if day.Kind != sun.Normal {
				continue
			}
			if off := After(firsts[i].at, day.Rise); s.Earliest == nil || off < s.Earliest.Offset {
				s.Earliest = &Moment{firsts[i].species, firsts[i].at, off}
			}
			if off := After(lasts[i].at, day.Set); s.Latest == nil || off > s.Latest.Offset {
				s.Latest = &Moment{lasts[i].species, lasts[i].at, off}
			}
		}
	}

	if s.Listened, err = st.HeardAny(start, end); err != nil {
		return Summary{}, err
	}
	if s.Listened && where != nil {
		if err := s.dawn(st, starts[:n], now, loc, *where); err != nil {
			return Summary{}, err
		}
	}
	return s, nil
}

// species fills what is said species by species. history and heardHistory
// are what counted before the first day, seen and heard.
func (s *Summary) species(species map[string]*tallyDays, history, heardHistory map[string]store.Span, starts []time.Time, loc *time.Location) {
	for id, t := range species {
		row := SpeciesDays{Species: id, Visits: t.visits, Heard: t.heard, First: t.first, Last: t.last}
		// When it last came before: zero when it never counted before.
		came := history[id].Last
		if h := heardHistory[id].Last; h.After(came) {
			came = h
		}
		var back Return
		var arrived time.Time
		arrivedHeard := false
		for i, here := range t.days {
			if !here {
				continue
			}
			row.Days++
			if arrived.IsZero() {
				arrived, arrivedHeard = starts[i], !t.seenDays[i]
			}
			if away := BackAfter(came, starts[i], loc); away > back.Away {
				back = Return{Arrival{id, starts[i], !t.seenDays[i]}, away}
			}
			came = starts[i]
		}
		s.Table = append(s.Table, row)
		if history[id].Visits == 0 && heardHistory[id].Visits == 0 {
			s.New = append(s.New, Arrival{id, arrived, arrivedHeard})
		}
		if back.Away > 0 {
			s.Back = append(s.Back, back)
		}
	}
	slices.SortFunc(s.Table, func(a, b SpeciesDays) int {
		return cmp.Or(cmp.Compare(b.Visits, a.Visits), cmp.Compare(b.Heard, a.Heard), cmp.Compare(a.Species, b.Species))
	})
	slices.SortFunc(s.New, func(a, b Arrival) int {
		return cmp.Or(a.Day.Compare(b.Day), cmp.Compare(a.Species, b.Species))
	})
	slices.SortFunc(s.Back, func(a, b Return) int {
		return cmp.Or(cmp.Compare(b.Away, a.Away), cmp.Compare(a.Species, b.Species))
	})
	for _, r := range s.Table {
		if r.Visits == 0 || r.Visits < s.Table[0].Visits {
			break
		}
		s.Most, s.MostN = append(s.Most, r.Species), r.Visits
	}
}

// together runs each of fs on its own and returns their errors.
func together(fs ...func() error) error {
	errs := make([]error, len(fs))
	var wg sync.WaitGroup
	for i, f := range fs {
		wg.Go(func() { errs[i] = f() })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// dawn fills in the dawn chorus. A species the owner ruled out at the feeder is
// left out, as on the other pages.
func (s *Summary) dawn(st *store.Store, days []time.Time, now time.Time, loc *time.Location, where Where) error {
	fe, err := st.Feeder()
	if err != nil {
		return err
	}
	offsets := map[string][]time.Duration{}
	firstAt := map[string]time.Time{}
	for _, day := range days {
		sunDay := where.SunOn(day, loc)
		if sunDay.Kind != sun.Normal {
			s.NoRise = true
			continue
		}
		if sunDay.Rise.Add(-DawnBefore).After(now) {
			s.NotYet = true
			continue
		}
		heard, err := heardAround(st, fe, sunDay.Rise.Add(-DawnBefore), sunDay.Rise.Add(DawnAfter))
		if err != nil {
			return err
		}
		for id, at := range heard {
			offsets[id] = append(offsets[id], After(at, sunDay.Rise))
			firstAt[id] = at
		}
		if len(heard) > 0 {
			s.Mornings++
		}
	}
	for id, o := range offsets {
		slices.Sort(o)
		d := Dawn{Species: id, Mornings: len(o), Offset: (o[(len(o)-1)/2] + o[len(o)/2]) / 2}
		if len(days) == 1 {
			d.First = firstAt[id]
		}
		s.Dawn = append(s.Dawn, d)
	}
	slices.SortFunc(s.Dawn, func(a, b Dawn) int {
		return cmp.Or(cmp.Compare(b.Mornings, a.Mornings), cmp.Compare(a.Offset, b.Offset), cmp.Compare(a.Species, b.Species))
	})
	return nil
}

// ByWeek adds up daily counts into weeks that start on a Monday; the first and
// last may hold fewer days.
func ByWeek(daily []Count) []Count {
	var out []Count
	for _, c := range daily {
		if len(out) == 0 || c.Start.Weekday() == time.Monday {
			out = append(out, Count{Start: c.Start})
		}
		out[len(out)-1].Visits += c.Visits
	}
	return out
}

// ByMonth adds up daily counts into calendar months.
func ByMonth(daily []Count) []Count {
	var out []Count
	for _, c := range daily {
		if len(out) == 0 || c.Start.Day() == 1 {
			out = append(out, Count{Start: c.Start})
		}
		out[len(out)-1].Visits += c.Visits
	}
	return out
}
