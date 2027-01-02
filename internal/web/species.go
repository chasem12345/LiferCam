package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// The page of one species: what it has done at the feeder, over every live run.

const newestShown = 20

func speciesLink(id string) string { return "/species?" + url.Values{"id": {id}}.Encode() }

// regularityText is the label as the page writes it.
func regularityText(r stats.Regularity) string {
	if r == stats.NoLabel {
		return ""
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

type speciesChart struct {
	Heading, Empty string
	Chart          *chart
}

type speciesVisit struct {
	visitView
	Date string
}

type speciesData struct {
	Page
	Name, Sci, Regularity string
	Typical               string // when it usually comes (typical.go)
	First, Last           string
	LastAgo               string // "2 h ago"
	Pic                   string // the best picture of its newest visits, else a reference photo
	PicLink               string // the visit of the picture; "" for a reference photo
	RefPic                bool
	Visits, Days          int
	HeardN                int    // times heard
	HeardWaiting          bool   // heard, and the species has no yes yet: it does not count
	HeardAgo              string // when last heard, "5 min ago"
	Numbers               []bigNum
	Share                 string // what the label rests on
	Charts                []speciesChart
	Newest                []speciesVisit
	Heard                 *heardView // nil when it was never heard
	About                 *aboutView // the bird itself (about.go)
	Sounds                []soundView
	Never                 *neverForm // nil when there is nothing to rule out
}

func (s *Server) species(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.NotFound(w, r)
		return
	}
	f, err := stats.Load(s.Store, id, s.now(), s.loc())
	if err != nil {
		fail(w, err)
		return
	}
	heard, wasHeard, err := s.Store.HeardOf(id)
	if err != nil {
		fail(w, err)
		return
	}
	if f.Visits == 0 && !wasHeard && !s.known(id) {
		http.NotFound(w, r)
		return
	}
	pg, err := s.page(r, s.name(id)+" · LiferCam", "list")
	if err != nil {
		fail(w, err)
		return
	}
	d := speciesData{Page: pg, Name: s.name(id), Sci: s.sci(id), Visits: f.Visits, Days: f.Days}
	var own [12]ownMonth
	for i, n := range f.MonthsAll {
		own[i].Visits = n
	}
	// What was heard is tallied as visits are, so that its charts cover the same
	// days; a stretch of sound is one "visit" of no length here.
	sounds := stats.NewTally(s.now(), s.loc())
	if err := s.Store.HeardStarts(id, func(at time.Time) {
		own[at.In(s.loc()).Month()-1].Heard++
		sounds.Count(at, at)
	}); err != nil {
		fail(w, err)
		return
	}
	d.About = s.aboutSpecies(id, own)
	d.Refresh = d.About.Pending
	if wasHeard {
		v := s.heardView(heard, "Mon 2 Jan 2006, 3:04 pm")
		d.Heard = &v
		d.HeardN, d.HeardAgo, d.HeardWaiting = heard.Times, agoText(heard.Last, s.now(), s.loc()), !heard.Counted
	}
	if d.Sounds, d.Never, err = s.speciesSoundsOf(id, pg.Next); err != nil {
		fail(w, err)
		return
	}
	if f.Visits > 0 || wasHeard {
		h := sounds.Figures()
		var heardHours *[24]int
		var heardDays, heardMonths []stats.Count
		if wasHeard {
			heardHours, heardDays, heardMonths = &h.Hours30, h.Last30, h.Months
		}
		what := "Visits"
		if wasHeard {
			what = "Seen and heard"
		}
		const none = "Not seen or heard in the last 30 days."
		d.Charts = []speciesChart{
			{"By hour of the day, last 30 days", none, hourChart(what+" by hour of the day over the last 30 days", f.Hours30, heardHours)},
			{"Per day, last 30 days", none, dayChart(what+" per day over the last 30 days", f.Last30, heardDays)},
			{"Per month, last 12 months", "Not seen or heard in the last 12 months.", monthChart(what+" per month over the last 12 months", f.Months, heardMonths)},
		}
		d.Charts[0].Chart.shade(s.sunOn(s.startOfDay(s.now())))
	}
	// The days heard count towards how regular it is, once they count.
	if f.Regularity != stats.NoLabel {
		d.Regularity = regularityText(f.Regularity)
		d.Share = fmt.Sprintf("In the last %d days, seen or heard on %d of the %s with a visit or a sound of any kind.",
			stats.Window, f.SeenDays, plural(f.WatchedDays, "day", "days"))
	}
	if f.Visits > 0 {
		d.Typical = s.typical(f.HoursAll)
		d.First = f.First.In(s.loc()).Format("Mon 2 Jan 2006, 3:04 pm")
		d.Last = f.Last.In(s.loc()).Format("Mon 2 Jan 2006, 3:04 pm")
		d.LastAgo = agoText(f.Last, s.now(), s.loc())
		newest, err := s.Store.NewestCounted(id, newestShown)
		if err != nil {
			fail(w, err)
			return
		}
		kept, err := s.Store.Kept()
		if err != nil {
			fail(w, err)
			return
		}
		best := -1.0
		for _, e := range newest {
			d.Newest = append(d.Newest, speciesVisit{keptTag(s.visitView(e), e, kept), e.Start.In(s.loc()).Format(dateFormat)})
			if p := effP(e); p > best && e.BestFile != "" {
				best, d.Pic, d.PicLink = p, mediaURL(e.BestFile), visitLink(store.VisitRef{Run: e.Run, ID: e.ID})
			}
		}
	}
	if d.Pic == "" {
		d.Pic, d.RefPic = s.refPhoto(id), true
	}
	d.Numbers = s.speciesNumbers(f, heard, wasHeard)
	render(w, r, speciesTmpl, d)
}

// bigNum is one of the big numbers at the top of a page.
type bigNum struct {
	Label, Value, Note string
	Class              string // "seen", "heard" or ""
}

// speciesNumbers are the big numbers of a species page.
func (s *Server) speciesNumbers(f stats.Figures, heard store.HeardSpecies, wasHeard bool) []bigNum {
	const full = "Mon 2 Jan 2006, 3:04 pm"
	var out []bigNum
	when := func(label string, t time.Time) bigNum {
		t = t.In(s.loc())
		return bigNum{Label: label, Value: t.Format("2 Jan 2006"), Note: t.Format(full)}
	}
	ago := func(label string, t time.Time) bigNum {
		return bigNum{Label: label, Value: agoText(t, s.now(), s.loc()), Note: t.In(s.loc()).Format(full)}
	}
	if f.Visits > 0 {
		out = append(out, bigNum{Label: "Visits", Value: strconv.Itoa(f.Visits), Class: "seen"})
	}
	if wasHeard {
		n := bigNum{Label: "Times heard", Value: strconv.Itoa(heard.Times), Class: "heard"}
		if !heard.Counted {
			n.Label, n.Note = "Times heard, waiting", "Not counted until you say yes on the Check page."
		}
		out = append(out, n)
	}
	if f.Visits > 0 {
		out = append(out, bigNum{Label: "Days seen", Value: strconv.Itoa(f.Days)}, when("First seen", f.First), ago("Last seen", f.Last))
	} else if wasHeard {
		out = append(out, when("First heard", heard.First))
	}
	if wasHeard {
		out = append(out, ago("Last heard", heard.Last))
	}
	return out
}
