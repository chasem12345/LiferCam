package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"lifercam/internal/stats"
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
	First, Last           string
	Visits, Days          int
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
	d.About = s.aboutSpecies(id)
	d.Refresh = d.About.Pending
	if wasHeard {
		v := s.heardView(heard, "Mon 2 Jan 2006, 3:04 pm")
		d.Heard = &v
	}
	if d.Sounds, d.Never, err = s.speciesSoundsOf(id, pg.Next); err != nil {
		fail(w, err)
		return
	}
	if f.Visits > 0 {
		d.Regularity = regularityText(f.Regularity)
		d.First = f.First.In(s.loc()).Format("Mon 2 Jan 2006, 3:04 pm")
		d.Last = f.Last.In(s.loc()).Format("Mon 2 Jan 2006, 3:04 pm")
		if f.Regularity != stats.NoLabel {
			d.Share = fmt.Sprintf("In the last %d days, seen on %d of the %s with a visit of any kind.",
				stats.Window, f.SeenDays, plural(f.WatchedDays, "day", "days"))
		}
		const none = "No visits in the last 30 days."
		d.Charts = []speciesChart{
			{"By hour of the day, last 30 days", none, hourChart("Visits by hour of the day over the last 30 days", f.Hours30)},
			{"Per day, last 30 days", none, dayChart("Visits per day over the last 30 days", f.Last30)},
			{"Per month, last 12 months", "No visits in the last 12 months.", monthChart("Visits per month over the last 12 months", f.Months)},
		}
		d.Charts[0].Chart.shade(s.sunOn(s.startOfDay(s.now())))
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
		for _, e := range newest {
			d.Newest = append(d.Newest, speciesVisit{keptTag(s.visitView(e), e, kept), e.Start.In(s.loc()).Format(dateFormat)})
		}
	}
	render(w, r, speciesTmpl, d)
}
