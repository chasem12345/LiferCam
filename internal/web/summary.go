package web

// The summary of some days: what came, what was new, when it was busy and what
// was heard at dawn. The figures are worked out in internal/stats; here they
// are put into words. Everything comes from data on the box, sunrise included.

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/middle"
	"lifercam/internal/stats"
	"lifercam/internal/store"
	"lifercam/internal/sun"
)

// Whereabouts is where the feeder is, as far as the settings say: the country
// and state, and the exact location when the owner typed one.
type Whereabouts struct {
	Country, State      string
	Latitude, Longitude *float64
}

// LocationSetup is a Setup that can also save the exact location.
type LocationSetup interface {
	// SetLocation saves what was typed; two empty boxes clear it. The error is
	// plain words and does not quote what was typed.
	SetLocation(latitude, longitude string) error
	Whereabouts() Whereabouts
}

func (s *Server) summaryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /summary", s.summary)
	mux.HandleFunc("POST /settings/where", private(s.guard(s.needSetup(s.setWhere))))
}

// whereabouts is what the settings say now.
func (s *Server) whereabouts() Whereabouts {
	if l, ok := s.Setup.(LocationSetup); ok {
		return l.Whereabouts()
	}
	if s.Where != nil {
		return s.Where()
	}
	return Whereabouts{}
}

// sunPlace is the place the sun is worked out for and how to say which; nil
// when nothing says where the feeder is.
func sunPlace(w Whereabouts) (*stats.Where, string) {
	if w.Latitude != nil && w.Longitude != nil {
		return &stats.Where{Lat: *w.Latitude, Lon: *w.Longitude}, "your exact location"
	}
	for _, p := range []struct{ code, what string }{{w.State, "the middle of your state"}, {w.Country, "the middle of your country"}} {
		if lat, lon, ok := middle.Of(p.code); ok {
			return &stats.Where{Lat: lat, Lon: lon}, p.what
		}
	}
	return nil, ""
}

// ---- which days ----

const (
	rangeToday     = "today"
	rangeYesterday = "yesterday"
	rangeWeek      = "week"
	rangeLastWeek  = "lastweek"
	rangeMonth     = "month"
	rangeLastMonth = "lastmonth"
	rangeYear      = "year"

	// firstYear is earlier than anything LiferCam can have recorded.
	firstYear = 2000
)

var ranges = []struct{ id, text string }{
	{rangeToday, "Today"}, {rangeYesterday, "Yesterday"}, {rangeWeek, "This week"}, {rangeLastWeek, "Last week"},
	{rangeMonth, "This month"}, {rangeLastMonth, "Last month"}, {rangeYear, "This year"},
}

// rangeDays is the first and last day of a named range, seen from today. Weeks
// start on Monday. ok is false for a name that is not one.
func rangeDays(id string, today time.Time) (from, to time.Time, ok bool) {
	y, m, d := today.Date()
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, today.Location()) }
	monday := d - (int(today.Weekday())+6)%7
	switch id {
	case rangeToday:
		return today, today, true
	case rangeYesterday:
		return day(y, m, d-1), day(y, m, d-1), true
	case rangeWeek:
		return day(y, m, monday), today, true
	case rangeLastWeek:
		return day(y, m, monday-7), day(y, m, monday-1), true
	case rangeMonth:
		return day(y, m, 1), today, true
	case rangeLastMonth:
		return day(y, m-1, 1), day(y, m, 0), true
	case rangeYear:
		return day(y, 1, 1), today, true
	}
	return from, to, false
}

// pickRange reads the days asked for: from and to, else range, else today.
// problem says in plain words why what was asked for is not what is shown.
func (s *Server) pickRange(q url.Values) (from, to time.Time, id, problem string) {
	today := s.startOfDay(s.now())
	show := func(problem string) (time.Time, time.Time, string, string) { return today, today, rangeToday, problem }
	a, b := q.Get("from"), q.Get("to")
	if a == "" && b == "" {
		name := q.Get("range")
		if name == "" {
			name = rangeToday
		}
		if from, to, ok := rangeDays(name, today); ok {
			return from, to, name, ""
		}
		return show("LiferCam does not know that choice of days, so today is shown.")
	}
	// One date alone is that one day.
	if a == "" {
		a = b
	}
	if b == "" {
		b = a
	}
	from, err1 := time.ParseInLocation(dayFormat, a, s.loc())
	to, err2 := time.ParseInLocation(dayFormat, b, s.loc())
	if err1 != nil || err2 != nil {
		return show("That is not a date LiferCam can read, so today is shown. Write dates like 2026-12-26.")
	}
	if from.After(to) {
		from, to = to, from
	}
	switch {
	case from.After(today):
		return show("Those days have not come yet, so today is shown.")
	case to.Year() < firstYear:
		return show("LiferCam has nothing that old, so today is shown.")
	}
	if from.Year() < firstYear {
		from = time.Date(firstYear, 1, 1, 0, 0, 0, 0, s.loc())
	}
	if to.After(today) {
		to = today
	}
	return from, to, "", ""
}

// ---- words ----

// before names the days just before n days.
func before(n int) string {
	switch n {
	case 1:
		return "the day before"
	case 7:
		return "the week before"
	}
	return fmt.Sprintf("the %d days before", n)
}

func compared(now, then, days int) string {
	switch {
	case now > then:
		return fmt.Sprintf("%d more than %s", now-then, before(days))
	case now < then:
		return fmt.Sprintf("%d fewer than %s", then-now, before(days))
	}
	return "the same as " + before(days)
}

// length is a number of minutes as people say it.
func length(d time.Duration) string {
	m := int(d.Abs().Round(time.Minute) / time.Minute)
	switch {
	case m < 60:
		return plural(m, "minute", "minutes")
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// against says how a time stands to sunrise or sunset.
func against(off time.Duration, event string) string {
	switch {
	case off.Round(time.Minute) == 0:
		return "at " + event
	case off < 0:
		return length(off) + " before " + event
	}
	return length(off) + " after " + event
}

// list is "A", "A and B", "A, B and C"; after max names the rest are counted.
func list(names []string, max int) string {
	if len(names) > max+1 {
		names = append(append([]string{}, names[:max]...), fmt.Sprintf("%d more", len(names)-max))
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (s *Server) names(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = s.name(id)
	}
	return out
}

// highlights picks the lines at the top of a summary, by these rules, in this
// order. Each is left out when it has nothing to say.
//
//  1. The day with the most counted visits, when two or more days had visits
//     (of equal days, the first).
//  2. The species with the most counted visits (all of them when equal).
//  3. Up to 3 species back after stats.BackAfterDays or more, longest first.
//  4. The species seen on one day only, when three or more days had visits.
//  5. The visit that started earliest against that day's sunrise.
//  6. The visit that started latest against that day's sunset.
func (s *Server) highlights(sm stats.Summary) []string {
	var out []string
	many := sm.Days > 1
	if sm.Busiest.Visits > 0 {
		out = append(out, fmt.Sprintf("The busiest day was %s, with %s.", sm.Busiest.Start.Format(dateFormat), plural(sm.Busiest.Visits, "visit", "visits")))
	}
	switch names := s.names(sm.Most); {
	case len(names) == 1:
		out = append(out, fmt.Sprintf("%s came most, with %s.", names[0], plural(sm.MostN, "visit", "visits")))
	case len(names) > 1 && len(names) <= 3:
		out = append(out, fmt.Sprintf("%s came most, with %s each.", list(names, 3), plural(sm.MostN, "visit", "visits")))
	}
	for i, r := range sm.Back {
		if i == 3 {
			break
		}
		line := fmt.Sprintf("%s was back after %d days away", s.name(r.Species), r.Away)
		if many {
			line += ", on " + r.Day.Format(dateFormat)
		}
		out = append(out, line+".")
	}
	if len(sm.Once) > 0 {
		out = append(out, "Seen on one day only: "+list(s.names(sm.Once), 4)+".")
	}
	moment := func(m *stats.Moment, one, over, event string) {
		if m == nil {
			return
		}
		at := m.At.In(s.loc())
		if !many {
			out = append(out, fmt.Sprintf("%s: %s at %s, %s.", one, s.name(m.Species), at.Format(clockFmt), against(m.Offset, event)))
			return
		}
		out = append(out, fmt.Sprintf("%s: %s on %s at %s, %s.", over, s.name(m.Species), at.Format(dateFormat), at.Format(clockFmt), against(m.Offset, event)))
	}
	moment(sm.Earliest, "First visit", "Earliest against sunrise", "sunrise")
	moment(sm.Latest, "Last visit", "Latest against sunset", "sunset")
	return out
}

// ---- the page ----

type fact struct{ Name, Value, Note string }

type link struct {
	Name, Link, Text string
}

type summaryRow struct {
	Name, Sci, Link string
	Visits, Days    int
	Heard           int       // times heard
	First, Last     [2]string // seen or heard: the day (empty for a one-day summary) and the time
	Ribbon          *ribbon   // the day's strip, for a one-day summary
	species         string
	first, last     time.Time
}

type dawnRow struct {
	Name, Link string
	When, Sun  string // one day: the time; more: the mornings; then against sunrise
}

type summaryData struct {
	Page
	Heading, Problem string
	Choices          []sortLink
	FromValue        string
	ToValue          string
	One              bool // one day is asked about

	Facts      []fact
	FactsNote  string
	HeardOnly  int // rows of species only heard
	Waiting    string
	New        []link
	Highlights []string
	HourChart  *chart
	DayTitle   string
	DayChart   *chart
	Rows       []summaryRow
	Axis       *ribbon // the hours over the strips; nil with none
	Legend     ribbonLegend

	Sun       []string
	SunNote   string
	DawnNote  string // why there is no table
	DawnIntro string
	DawnRows  []dawnRow
	DawnMore  string
}

const dawnShown = 10

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	from, to, chosen, problem := s.pickRange(r.URL.Query())
	where, whereName := sunPlace(s.whereabouts())
	sm, err := stats.LoadSummary(s.Store, from, to, s.now(), s.loc(), where)
	if err != nil {
		fail(w, err)
		return
	}
	pg, err := s.page(r, "Summary · LiferCam", "summary")
	if err != nil {
		fail(w, err)
		return
	}
	d := summaryData{Page: pg, Problem: problem, One: sm.Days == 1,
		FromValue: sm.From.Format(dayFormat), ToValue: sm.To.Format(dayFormat)}
	for _, c := range ranges {
		d.Choices = append(d.Choices, sortLink{c.text, "/summary?" + url.Values{"range": {c.id}}.Encode(), c.id == chosen})
	}
	d.Heading = sm.From.Format(dateFormat)
	if !d.One {
		d.Heading += " to " + sm.To.Format(dateFormat)
	}
	heard, err := s.summaryHeard(sm)
	if err != nil {
		fail(w, err)
		return
	}
	s.summaryFacts(&d, sm, heard)
	for _, a := range sm.New {
		d.New = append(d.New, link{s.name(a.Species), speciesLink(a.Species), "first on " + a.Day.Format(dateFormat)})
	}
	d.Highlights = s.highlights(sm)
	what := "Visits"
	if heard.times > 0 {
		what = "Seen and heard"
	}
	d.HourChart = hourChart(what+" by hour of the day, "+d.Heading, sm.Hours, &heard.hours)
	if !d.One {
		d.DayTitle, d.DayChart = periodChart(what, d.Heading, sm.Daily, heard.daily)
	}
	s.summaryRows(&d, sm, heard)
	if d.One {
		var today *daySun
		if where != nil {
			today = s.sunAt(*where, sm.From)
		}
		d.HourChart.shade(today)
		if err := s.summaryRibbons(&d, sm, today); err != nil {
			fail(w, err)
			return
		}
	}
	s.summarySun(&d, sm, where, whereName)
	s.summaryDawn(&d, sm, where)
	render(w, r, summaryTmpl, d)
}

// heardDays is what was heard over the days of a summary, by the same rules as
// the day page: not taken out, not held back, not ruled out.
type heardDays struct {
	species []store.HeardSpecies // the most often heard first
	hours   [24]int
	daily   []stats.Count // one for every day of the summary, as Summary.Daily
	times   int
	before  int // times heard in as many days just before
}

func (s *Server) summaryHeard(sm stats.Summary) (heardDays, error) {
	end := sm.To.AddDate(0, 0, 1)
	h := heardDays{daily: make([]stats.Count, len(sm.Daily))}
	for i, c := range sm.Daily {
		h.daily[i].Start = c.Start
	}
	sp, err := s.Store.HeardIn("", sm.From, end)
	if err != nil {
		return h, err
	}
	if h.species, err = s.notRuledOut(sp); err != nil || len(h.species) == 0 {
		return h, err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return h, err
	}
	err = s.Store.EachHeard(sm.From, end, func(id string, at time.Time) {
		if fe[id].Answer == store.AnswerNever {
			return
		}
		h.times++
		h.hours[at.In(s.loc()).Hour()]++
		if i := sort.Search(len(h.daily), func(i int) bool { return h.daily[i].Start.After(at) }) - 1; i >= 0 {
			h.daily[i].Visits++
		}
	})
	if err != nil || sm.Before == nil {
		return h, err
	}
	before, err := s.Store.HeardIn("", sm.From.AddDate(0, 0, -sm.Days), sm.From)
	if err != nil {
		return h, err
	}
	if before, err = s.notRuledOut(before); err != nil {
		return h, err
	}
	for _, b := range before {
		h.before += b.Times
	}
	return h, nil
}

func (s *Server) summaryFacts(d *summaryData, sm stats.Summary, heard heardDays) {
	add := func(name string, now int, then func(stats.Totals) int) {
		f := fact{Name: name, Value: strconv.Itoa(now)}
		if sm.Before != nil && then != nil {
			f.Note = compared(now, then(*sm.Before), sm.Days)
		}
		d.Facts = append(d.Facts, f)
	}
	add("Visits counted", sm.Visits, func(t stats.Totals) int { return t.Visits })
	add("Times heard", heard.times, func(stats.Totals) int { return heard.before })
	add("Species seen", sm.Species, func(t stats.Totals) int { return t.Species })
	seen := map[string]bool{}
	for _, r := range sm.Table {
		seen[r.Species] = true
	}
	for _, h := range heard.species {
		if !seen[h.Species] {
			d.HeardOnly++
		}
	}
	add("Heard only", d.HeardOnly, nil)
	if !d.One {
		add("Days watched", sm.Watched, func(t stats.Totals) int { return t.Watched })
		d.FactsNote = fmt.Sprintf("Watched means a visit of any kind was recorded that day: %d of %s.", sm.Watched, plural(sm.Days, "day", "days"))
	}
	if sm.Before != nil && sm.To.Equal(s.startOfDay(s.now())) {
		d.FactsNote = strings.TrimSpace(d.FactsNote + " Today is not over yet.")
	}
	switch {
	case sm.Waiting == 1:
		d.Waiting = "1 visit is waiting for your check and is not counted here."
	case sm.Waiting > 1:
		d.Waiting = fmt.Sprintf("%d visits are waiting for your check and are not counted here.", sm.Waiting)
	}
}

// summaryRows lists every species seen, most visits first, then those only
// heard, the most often heard first. Each says when it was first and last seen
// or heard.
func (s *Server) summaryRows(d *summaryData, sm stats.Summary, heard heardDays) {
	when := func(t time.Time) [2]string {
		t = t.In(s.loc())
		switch {
		case d.One:
			return [2]string{"", t.Format(clockFmt)}
		case sm.From.Year() == sm.To.Year():
			return [2]string{t.Format("Mon 2 Jan"), t.Format(clockFmt)}
		}
		return [2]string{t.Format(dateFormat), t.Format(clockFmt)}
	}
	at := map[string]int{}
	for _, r := range sm.Table {
		at[r.Species] = len(d.Rows)
		d.Rows = append(d.Rows, summaryRow{species: r.Species, Name: s.name(r.Species), Sci: s.sci(r.Species), Link: speciesLink(r.Species),
			Visits: r.Visits, Days: r.Days, first: r.First, last: r.Last})
	}
	for _, h := range heard.species {
		i, ok := at[h.Species]
		if !ok {
			i = len(d.Rows)
			d.Rows = append(d.Rows, summaryRow{species: h.Species, Name: s.name(h.Species), Sci: s.sci(h.Species), Link: speciesLink(h.Species),
				first: h.First, last: h.Last})
		}
		row := &d.Rows[i]
		row.Heard = h.Times
		if h.First.Before(row.first) {
			row.first = h.First
		}
		if h.Last.After(row.last) {
			row.last = h.Last
		}
	}
	for i := range d.Rows {
		d.Rows[i].First, d.Rows[i].Last = when(d.Rows[i].first), when(d.Rows[i].last)
	}
}

// sunLine is one day's sunrise and sunset.
func sunLine(day sun.Day, loc *time.Location) string {
	switch day.Kind {
	case sun.AlwaysUp:
		return "the sun does not set."
	case sun.AlwaysDown:
		return "the sun does not rise."
	}
	return fmt.Sprintf("sunrise %s, sunset %s, %s of daylight.",
		day.Rise.In(loc).Format(clockFmt), day.Set.In(loc).Format(clockFmt), length(day.Length()))
}

func (s *Server) summarySun(d *summaryData, sm stats.Summary, where *stats.Where, whereName string) {
	if where == nil {
		d.SunNote = "No sunrise or sunset: LiferCam does not know where the feeder is. Choose a country and state in Settings, or type the exact location there."
		return
	}
	d.Sun = []string{sm.From.Format(dateFormat) + ": " + sunLine(*sm.SunFirst, s.loc())}
	if !d.One {
		d.Sun = append(d.Sun, sm.To.Format(dateFormat)+": "+sunLine(*sm.SunLast, s.loc()))
		switch change := sm.SunLast.Length() - sm.SunFirst.Length(); {
		case change.Round(time.Minute) == 0:
			d.Sun = append(d.Sun, "The day is the same length at both ends.")
		case change > 0:
			d.Sun = append(d.Sun, "The day got "+length(change)+" longer from the first to the last.")
		default:
			d.Sun = append(d.Sun, "The day got "+length(change)+" shorter from the first to the last.")
		}
	}
	d.SunNote = "Worked out on this box for " + whereName + "."
	if sm.SunFirst.Kind == sun.Normal && whereName != "your exact location" {
		d.SunNote += " Type the exact location in Settings for closer times."
	}
}

func (s *Server) summaryDawn(d *summaryData, sm stats.Summary, where *stats.Where) {
	d.DawnIntro = fmt.Sprintf("Birds heard from %s before sunrise to %d minutes after, named from sound alone. They are not counted as visits.",
		length(stats.DawnBefore), int(stats.DawnAfter/time.Minute))
	switch {
	case !sm.Listened:
		d.DawnNote = "LiferCam was not listening: nothing was heard in these days."
		return
	case where == nil:
		d.DawnNote = "The dawn chorus needs the time of sunrise, so LiferCam needs to know where the feeder is."
		return
	case len(sm.Dawn) == 0 && d.One && sm.NotYet:
		d.DawnNote = "Sunrise is still to come."
		return
	case len(sm.Dawn) == 0 && d.One && sm.NoRise:
		d.DawnNote = "There is no dawn chorus: the sun does not rise or set on this day."
		return
	case len(sm.Dawn) == 0:
		d.DawnNote = "No bird was heard around sunrise."
		return
	}
	for i, x := range sm.Dawn {
		if i == dawnShown && !d.One {
			d.DawnMore = fmt.Sprintf("And %s heard on fewer mornings, or later.", plural(len(sm.Dawn)-dawnShown, "more species", "more species"))
			break
		}
		row := dawnRow{Name: s.name(x.Species), Link: speciesLink(x.Species), Sun: against(x.Offset, "sunrise")}
		if d.One {
			row.When = x.First.In(s.loc()).Format(clockFmt)
		} else {
			row.When = fmt.Sprintf("%d of %d", x.Mornings, sm.Mornings)
		}
		d.DawnRows = append(d.DawnRows, row)
	}
}

// periodChart is the visits over the days: a bar a day up to two months, a week
// up to two years, else a month.
func periodChart(what, heading string, daily, heardDaily []stats.Count) (title string, c *chart) {
	per, bars, sounds, layout := "day", daily, heardDaily, "2 Jan"
	switch {
	case len(daily) > 731:
		per, bars, sounds, layout = "month", stats.ByMonth(daily), stats.ByMonth(heardDaily), "Jan 2006"
	case len(daily) > 62:
		per, bars, sounds = "week", stats.ByWeek(daily), stats.ByWeek(heardDaily)
	}
	names, values := make([]string, len(bars)), make([]int, len(bars))
	var heard []int
	if len(sounds) == len(bars) {
		heard = counts(sounds)
	}
	for i, b := range bars {
		values[i] = b.Visits
		switch per {
		case "month":
			names[i] = b.Start.Format(layout)
		case "week":
			names[i] = "Week of " + b.Start.Format("Mon 2 Jan")
		default:
			names[i] = b.Start.Format("Mon 2 Jan")
		}
	}
	title = what + " per " + per
	c = pairChart(title+", "+heading, per, names, values, heard)
	if c != nil {
		// At most six dates under it, so that they do not run into each other.
		step := (len(bars) + 5) / 6
		for i := 0; i < len(bars); i += step {
			anchor := "start"
			if i*8 > len(bars)*7 {
				anchor = "end"
			}
			c.tick(i, len(bars), anchor, bars[i].Start.Format(layout))
		}
	}
	return title, c
}

// ---- the Settings card ----

type whereView struct {
	Shown               bool
	Latitude, Longitude string
}

func (s *Server) whereView() whereView {
	l, ok := s.Setup.(LocationSetup)
	if !ok {
		return whereView{}
	}
	w := l.Whereabouts()
	text := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	return whereView{true, text(w.Latitude), text(w.Longitude)}
}

func (s *Server) setWhere(w http.ResponseWriter, r *http.Request) {
	l, ok := s.Setup.(LocationSetup)
	if !ok {
		http.NotFound(w, r)
		return
	}
	lat, lon := r.PostFormValue("latitude"), r.PostFormValue("longitude")
	if err := l.SetLocation(lat, lon); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if strings.TrimSpace(lat) == "" {
		s.done(w, r, "nowhere")
		return
	}
	s.done(w, r, "where")
}

func init() {
	doneLines["where"] = "Saved. Sunrise and sunset are worked out for that place."
	doneLines["nowhere"] = "Saved. Sunrise and sunset are worked out for the middle of your state."
}
