// Package stats turns visits into figures: how many and when, over days, hours
// and months, and how regular a species is. It holds no page and no SQL; the
// store says which visits count.
//
// Days, hours and months are those of the time zone given.
package stats

import (
	"time"

	"lifercam/internal/store"
)

const (
	// Window is how many days, today included, "how regular" looks at.
	Window = 30
	// MinWatchedDays is how many days with any visit or sound the window needs
	// before a species gets a label.
	MinWatchedDays = 7
	// The least share of watched days a species is seen on for each label;
	// below OccasionalShare it is rare.
	DailyShare      = 0.8
	RegularShare    = 0.4
	OccasionalShare = 0.1
	// BackAfterDays is the shortest gap, in days, that makes a species "back".
	BackAfterDays = 7
	// Months is how many months Figures.Months covers, the present one included.
	Months = 12
)

// Regularity is how regular a species is; NoLabel while too few days are watched.
type Regularity string

// The labels.
const (
	NoLabel    Regularity = ""
	Daily      Regularity = "daily"
	Regular    Regularity = "regular"
	Occasional Regularity = "occasional"
	Rare       Regularity = "rare"
)

// Label says how regular a species seen on seen of watched days is.
func Label(seen, watched int) Regularity {
	if watched < MinWatchedDays {
		return NoLabel
	}
	switch share := float64(seen) / float64(watched); {
	case share >= DailyShare:
		return Daily
	case share >= RegularShare:
		return Regular
	case share >= OccasionalShare:
		return Occasional
	}
	return Rare
}

// date is the calendar day of t in loc, held as midnight UTC so that counting
// days is not upset by clocks changing.
func date(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func daysBetween(a, b time.Time) int { return int(b.Sub(a) / (24 * time.Hour)) }

// BackAfter is the number of days from the day of last to the day of seen, when
// that is BackAfterDays or more, else 0. A zero last (never seen before) is 0.
func BackAfter(last, seen time.Time, loc *time.Location) int {
	if last.IsZero() {
		return 0
	}
	if n := daysBetween(date(last, loc), date(seen, loc)); n >= BackAfterDays {
		return n
	}
	return 0
}

// Recent gathers the last Window days, for the labels of many species at once.
type Recent struct {
	loc     *time.Location
	today   time.Time
	watched map[time.Time]bool
	seen    map[string]map[time.Time]bool
}

// NewRecent makes an empty Recent ending on the day of now.
func NewRecent(now time.Time, loc *time.Location) *Recent {
	return &Recent{loc: loc, today: date(now, loc), watched: map[time.Time]bool{}, seen: map[string]map[time.Time]bool{}}
}

func (r *Recent) in(day time.Time) bool {
	n := daysBetween(day, r.today)
	return n >= 0 && n < Window
}

// Watched notes that a visit or a detection heard, of any kind, was recorded
// at this time.
func (r *Recent) Watched(at time.Time) {
	if d := date(at, r.loc); r.in(d) {
		r.watched[d] = true
	}
}

// Seen notes a counted visit of a species, or a counted detection heard.
func (r *Recent) Seen(species string, at time.Time) {
	d := date(at, r.loc)
	if !r.in(d) {
		return
	}
	if r.seen[species] == nil {
		r.seen[species] = map[time.Time]bool{}
	}
	r.seen[species][d] = true
}

// Label is how regular the species is.
func (r *Recent) Label(species string) Regularity { return Label(len(r.seen[species]), len(r.watched)) }

// Count is the visits of one day or month.
type Count struct {
	// Start is the start of the day or month.
	Start  time.Time
	Visits int
}

// Figures are the figures of one species, or of the whole feeder.
type Figures struct {
	First, Last time.Time // zero when there are no visits
	Visits      int
	Days        int // days with at least one visit

	Last7     []Count // one per day, oldest first, the last is today
	Last30    []Count
	Months    []Count // the last 12 months, oldest first
	HoursDay  [24]int // today, by hour of the day
	Hours30   [24]int // the last 30 days, by hour of the day
	HoursAll  [24]int // every visit, by hour of the day
	MonthsAll [12]int // every visit, by month of the year, January first

	WatchedDays int // of the last 30, those with any recorded visit
	SeenDays    int // of the last 30, those it was seen or heard on (counted)
	Regularity  Regularity
	BackAfter   int // when seen or heard today after BackAfterDays or more, the gap; else 0
}

// Tally builds Figures from visits handed to it one at a time, in any order.
// Counted detections of a bird heard (Heard) add no visit, but their days
// count as days it came: for the regularity and for "back after".
type Tally struct {
	loc      *time.Location
	recent   *Recent
	f        Figures
	days     map[time.Time]bool
	perDay   [Window]int        // by age in days, 0 is today
	perMonth [Months]int        // by age in months
	previous time.Time          // the newest day seen or heard before today
	present  map[time.Time]bool // the days seen or heard
}

// NewTally makes an empty Tally as of now.
func NewTally(now time.Time, loc *time.Location) *Tally {
	return &Tally{loc: loc, recent: NewRecent(now, loc), days: map[time.Time]bool{}, present: map[time.Time]bool{}}
}

// Watched notes that a visit or a detection heard, of any kind, was recorded
// at this time.
func (t *Tally) Watched(at time.Time) { t.recent.Watched(at) }

// came notes a day the species was seen or heard.
func (t *Tally) came(at time.Time) {
	day := date(at, t.loc)
	t.present[day] = true
	if day.Before(t.recent.today) && day.After(t.previous) {
		t.previous = day
	}
	t.recent.Seen("", at)
}

// Heard adds a counted detection of a bird heard: the day counts as one it
// came, and no visit is added.
func (t *Tally) Heard(at time.Time) { t.came(at) }

// Count adds a counted visit.
func (t *Tally) Count(start, end time.Time) {
	local := start.In(t.loc)
	day, today := date(start, t.loc), t.recent.today
	t.f.Visits++
	if t.f.First.IsZero() || start.Before(t.f.First) {
		t.f.First = start
	}
	if end.After(t.f.Last) {
		t.f.Last = end
	}
	t.days[day] = true
	t.f.HoursAll[local.Hour()]++
	t.f.MonthsAll[local.Month()-1]++
	t.came(start)
	if age := daysBetween(day, today); t.recent.in(day) {
		t.perDay[age]++
		t.f.Hours30[local.Hour()]++
		if age == 0 {
			t.f.HoursDay[local.Hour()]++
		}
	}
	months := (today.Year()-day.Year())*12 + int(today.Month()) - int(day.Month())
	if months >= 0 && months < Months && !day.After(today) {
		t.perMonth[months]++
	}
}

// Figures returns what has been gathered.
func (t *Tally) Figures() Figures {
	f := t.f
	f.Days = len(t.days)
	y, m, d := t.recent.today.Date()
	days := make([]Count, Window)
	for i := range days {
		age := Window - 1 - i
		days[i] = Count{Start: time.Date(y, m, d-age, 0, 0, 0, 0, t.loc), Visits: t.perDay[age]}
	}
	f.Last30, f.Last7 = days, days[Window-7:]
	f.Months = make([]Count, Months)
	for i := range f.Months {
		age := Months - 1 - i
		f.Months[i] = Count{Start: time.Date(y, m-time.Month(age), 1, 0, 0, 0, 0, t.loc), Visits: t.perMonth[age]}
	}
	f.WatchedDays, f.SeenDays = len(t.recent.watched), len(t.recent.seen[""])
	f.Regularity = t.recent.Label("")
	if t.present[t.recent.today] && !t.previous.IsZero() {
		if n := daysBetween(t.previous, t.recent.today); n >= BackAfterDays {
			f.BackAfter = n
		}
	}
	return f
}

// windowStart is a time safely before the first day of the window.
func windowStart(now time.Time) time.Time { return now.AddDate(0, 0, -Window-2) }

// Load returns the figures of a species, or with species "" of the whole
// feeder, across the live runs as of now. Its counted detections heard count
// for the days it came; a day with a detection heard of any kind is a day
// watched, as one with a visit is.
func Load(st *store.Store, species string, now time.Time, loc *time.Location) (Figures, error) {
	t := NewTally(now, loc)
	if err := watchedDays(st, windowStart(now), time.Time{}, t.Watched); err != nil {
		return Figures{}, err
	}
	if err := st.EachCounted("", species, time.Time{}, time.Time{}, func(v store.Counted) { t.Count(v.Start, v.End) }); err != nil {
		return Figures{}, err
	}
	err := st.EachHeard(time.Time{}, time.Time{}, func(h store.Counted) {
		if species == "" || h.Species == species {
			t.Heard(h.Start)
		}
	})
	if err != nil {
		return Figures{}, err
	}
	return t.Figures(), nil
}

// watchedDays calls fn with the start of every visit and of every detection
// heard in [from, to), counted or not.
func watchedDays(st *store.Store, from, to time.Time, fn func(time.Time)) error {
	if err := st.EachStart("", from, to, fn); err != nil {
		return err
	}
	return st.EachHeardStart(from, to, fn)
}
