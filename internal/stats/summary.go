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

// Totals are the headline numbers of some days.
type Totals struct {
	Visits  int // counted visits
	Species int // species with a counted visit
	Watched int // days with a visit of any kind
}

// Arrival is a species and a day.
type Arrival struct {
	Species string
	Day     time.Time
}

// Return is a species seen again after Away days.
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
	Visits, Days int
	First, Last  time.Time // the first start and the latest end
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
	Waiting int // named visits still waiting for the owner's yes
	// Before is the same number of days just before; nil when nothing at all
	// was recorded then.
	Before *Totals

	New   []Arrival // species counted for the first time ever, by day
	Table []SpeciesDays
	Hours [24]int // counted visits by the hour they started
	Daily []Count // counted visits, one for every day, oldest first

	// Highlights. Busiest is the day with the most visits, set only when two or
	// more days have visits. Most are the species with the most visits. Back are
	// those seen again after BackAfterDays or more, longest gap first. Once are
	// those seen on one day only, set only when three or more days have visits.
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
	visits      int
	days        []bool
	first, last time.Time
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
	s := Summary{From: start, To: starts[n-1], Days: n, Daily: make([]Count, n)}
	for i := range s.Daily {
		s.Daily[i].Start = starts[i]
	}

	// The days asked about, the history before them and the days just before are
	// three readings that need nothing from each other, so they are made side by
	// side; a year is then done in the time of the longest.
	species := map[string]*tallyDays{}
	watched := make([]bool, n)
	firsts, lasts := make([]edge, n), make([]edge, n)
	prevStart := time.Date(y, m, d-n, 0, 0, 0, 0, loc)
	var history, previous map[string]store.Span
	prevWatched := map[time.Time]bool{}
	err := together(
		func() error {
			return st.EachVisitIn(start, end, func(v store.Counted, counted bool) {
				i := sort.Search(n, func(i int) bool { return starts[i+1].After(v.Start) })
				if i >= n {
					return
				}
				watched[i] = true
				if !counted {
					if v.Species != "" {
						s.Waiting++
					}
					return
				}
				t := species[v.Species]
				if t == nil {
					t = &tallyDays{days: make([]bool, n), first: v.Start, last: v.End}
					species[v.Species] = t
				}
				t.visits++
				t.days[i] = true
				if v.Start.Before(t.first) {
					t.first = v.Start
				}
				if v.End.After(t.last) {
					t.last = v.End
				}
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
		func() (err error) {
			history, previous, err = st.CountedSpans(prevStart, start)
			return err
		},
		func() error {
			return st.EachWatched(prevStart, start, func(at time.Time) { prevWatched[date(at, loc)] = true })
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
	s.species(species, history, starts, loc)
	if len(prevWatched) > 0 {
		s.Before = &Totals{Species: len(previous), Watched: len(prevWatched)}
		for _, sp := range previous {
			s.Before.Visits += sp.Visits
		}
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

// species fills what is said species by species.
func (s *Summary) species(species map[string]*tallyDays, history map[string]store.Span, starts []time.Time, loc *time.Location) {
	for id, t := range species {
		row := SpeciesDays{Species: id, Visits: t.visits, First: t.first, Last: t.last}
		seen := history[id].Last // zero when it was never counted before
		var back Return
		var arrived time.Time
		for i, here := range t.days {
			if !here {
				continue
			}
			row.Days++
			if arrived.IsZero() {
				arrived = starts[i]
			}
			if away := BackAfter(seen, starts[i], loc); away > back.Away {
				back = Return{Arrival{id, starts[i]}, away}
			}
			seen = starts[i]
		}
		s.Table = append(s.Table, row)
		if history[id].Visits == 0 {
			s.New = append(s.New, Arrival{id, arrived})
		}
		if back.Away > 0 {
			s.Back = append(s.Back, back)
		}
	}
	slices.SortFunc(s.Table, func(a, b SpeciesDays) int {
		return cmp.Or(cmp.Compare(b.Visits, a.Visits), cmp.Compare(a.Species, b.Species))
	})
	slices.SortFunc(s.New, func(a, b Arrival) int {
		return cmp.Or(a.Day.Compare(b.Day), cmp.Compare(a.Species, b.Species))
	})
	slices.SortFunc(s.Back, func(a, b Return) int {
		return cmp.Or(cmp.Compare(b.Away, a.Away), cmp.Compare(a.Species, b.Species))
	})
	for _, r := range s.Table {
		if r.Visits < s.Table[0].Visits {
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
		heard, err := st.HeardBetween(sunDay.Rise.Add(-DawnBefore), sunDay.Rise.Add(DawnAfter))
		if err != nil {
			return err
		}
		any := false
		for id, at := range heard {
			if fe[id].Answer == store.AnswerNever {
				continue
			}
			any = true
			offsets[id] = append(offsets[id], After(at, sunDay.Rise))
			firstAt[id] = at
		}
		if any {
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
