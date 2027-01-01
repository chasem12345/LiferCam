package web

// What the species page says about the bird itself: reference photos and a
// short text fetched once and kept (internal/about), diet, habitat and
// migration from the table packed inside, and the months the species is around
// in the owner's region. All of it is read from the box; nothing here waits for
// the network.

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"lifercam/internal/about"
)

// SpeciesMonths is how often a species is recorded in the owner's region,
// month by month: its share of all bird records of that month.
type SpeciesMonths struct {
	Area       string // "Oklahoma"
	Share      [12]float64
	Has        [12]bool // the month has counts
	Records    float64  // the species' records in the state over the year
	Credit     []string
	LicenseURL string
}

type aboutPhoto struct {
	Src, Alt            string
	Credit              string // the source's own words
	Licence, LicenceURL string
	Page                string // the photo at iNaturalist
}

type aboutView struct {
	Photos  []aboutPhoto
	Text    string
	Article string // the article's address
	Excerpt string // "The opening of the article" or "Shortened"
	Pending bool   // being fetched now

	Traits                          []string
	TraitsCredit, TraitsURL         string
	TraitsLicense, TraitsLicenseURL string
	LicenseURL                      string // of Wikipedia's text

	Sections []about.Section

	Chart       *monthsChart
	Season      string // when it is around, by the state's records
	MonthsTitle string
	MonthsNone  string // said where the state has no record of it
	Region      SpeciesMonths
}

// Any says there is something to show.
func (v *aboutView) Any() bool {
	return v != nil && (len(v.Photos) > 0 || v.Text != "" || v.Pending || len(v.Traits) > 0 || v.MonthsTitle != "")
}

const wikipediaLicenseURL = "https://creativecommons.org/licenses/by-sa/4.0/"

// aboutSpecies gathers what is known of a species and, when the setting allows,
// asks for what is missing to be fetched in the background.
func (s *Server) aboutSpecies(id string, own [12]ownMonth) *aboutView {
	v := &aboutView{
		Traits: about.Traits(id), TraitsCredit: about.TraitsCredit, TraitsURL: about.TraitsURL,
		TraitsLicense: about.TraitsLicense, TraitsLicenseURL: about.TraitsLicenseURL, LicenseURL: wikipediaLicenseURL,
	}
	if s.About != nil && s.known(id) {
		v.Pending = s.About.Want(id, s.sci(id), s.name(id))
		if e, ok := s.About.Get(id); ok {
			if e.Wikipedia.Text != "" {
				v.Text, v.Article, v.Excerpt = e.Wikipedia.Text, e.Wikipedia.URL, "The opening of the article."
				if e.Wikipedia.Shortened {
					v.Excerpt = "The opening of the article, cut short."
				}
				if v.Sections = e.Sections.List; len(v.Sections) > 0 {
					v.Excerpt = "The opening of the article and of some of its sections, cut short."
				}
			}
			for _, p := range e.INat.Photos {
				l, open := about.Licence(p.License)
				if !open {
					continue
				}
				v.Photos = append(v.Photos, aboutPhoto{
					Src: "/about/photo?" + url.Values{"id": {id}, "photo": {strconv.FormatInt(p.ID, 10)}}.Encode(),
					Alt: "Reference photo of " + s.name(id), Credit: strings.Join(strings.Fields(p.Attribution), " "),
					Licence: l.Name, LicenceURL: l.URL, Page: p.PageURL,
				})
			}
		}
	}
	if s.Months != nil {
		if m, ok := s.Months(id); ok {
			v.Region = m
			v.MonthsTitle = "Around in " + m.Area + " by month"
			v.Season = season(m)
			v.Chart = regionChart(m, own, s.now().In(s.loc()).Month())
			if v.Chart == nil || len(v.Chart.Bars) == 0 {
				v.MonthsNone = "No records of this species in " + m.Area + " in the counts."
			}
		}
	}
	return v
}

func percent(f float64) string {
	p := f * 100
	switch {
	case p <= 0:
		return "none"
	case p < 0.1:
		return "under 0.1%"
	case p < 10:
		return strconv.FormatFloat(p, 'f', 1, 64) + "%"
	}
	return strconv.FormatFloat(math.Round(p), 'f', 0, 64) + "%"
}

// aboutPhotoFile serves one kept photo from the box.
func (s *Server) aboutPhotoFile(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.ParseInt(r.URL.Query().Get("photo"), 10, 64)
	if s.About == nil || err != nil {
		http.NotFound(w, r)
		return
	}
	data, kind, ok := s.About.PhotoData(r.URL.Query().Get("id"), n)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(data) //nolint:errcheck // the reader went away
}

// aboutTmpl is the block of the species page about the bird itself.
const aboutTmpl = monthsTmpl + `{{define "about"}}{{if .Any}}<style>
.ref { display: grid; grid-template-columns: repeat(auto-fill, minmax(130px, 1fr)); gap: 10px; max-width: 740px; margin: 0 0 10px; }
.ref figure { margin: 0; min-width: 0; }
.ref img { width: 100%; aspect-ratio: 4 / 3; object-fit: contain; border-radius: 10px; background: var(--pic); display: block; }
.ref figcaption, .credit { font-size: 12px; color: var(--dim); overflow-wrap: anywhere; }
.wiki summary { padding: 6px 0; }
.wiki p { margin: 0 0 8px; }
.season { font-weight: 700; margin: 0 0 8px; }
.months rect.now { fill: var(--soft); }
.months circle { fill: var(--text); stroke: var(--card); stroke-width: 2; }
.months text.nowname { fill: var(--text); font-weight: 700; }
.key { display: inline-block; width: 9px; height: 9px; margin-right: 6px; }
.barkey { background: var(--accent); }
.dotkey { background: var(--text); border-radius: 50%; }
.nowkey { background: var(--soft); border: 1px solid var(--line); }
</style>
<h2>About this bird</h2>
<section class="card">
{{if .Photos}}<div class="ref">{{range .Photos}}<figure><img src="{{at .Src}}" alt="{{.Alt}}" loading="lazy">
<figcaption>Reference photo. {{.Credit}} &middot; <a href="{{.LicenceURL}}" rel="noreferrer noopener">{{.Licence}}</a> &middot; <a href="{{.Page}}" rel="noreferrer noopener">via iNaturalist</a></figcaption></figure>
{{end}}</div>{{end}}
{{if .Text}}<p>{{.Text}}</p>
{{range .Sections}}<details class="wiki"><summary class="linkish">{{.Heading}}</summary><p>{{.Text}}</p></details>
{{end}}<p class="credit">From Wikipedia, <a href="{{.LicenseURL}}" rel="noreferrer noopener">CC BY-SA 4.0</a>. {{.Excerpt}} <a href="{{.Article}}" rel="noreferrer noopener">Read the article</a></p>{{end}}
{{if .Pending}}<p class="dim">Getting the text and photos. This page reloads by itself.</p>{{end}}
{{if .Traits}}{{range .Traits}}<div>{{.}}</div>{{end}}
<p class="credit">For the species as a whole. <a href="{{.TraitsURL}}" rel="noreferrer noopener">{{.TraitsCredit}}</a>, <a href="{{.TraitsLicenseURL}}" rel="noreferrer noopener">{{.TraitsLicense}}</a></p>{{end}}
</section>
{{if .MonthsTitle}}<h2>{{.MonthsTitle}}</h2>
{{if .Chart}}<section class="card">{{with .Season}}<p class="season">{{.}}</p>{{end}}
{{template "months" .Chart}}
{{with .MonthsNone}}<p class="chartnote">{{.}}</p>{{end}}
<details><summary class="linkish">Where these counts come from</summary>
{{range .Region.Credit}}<p class="credit">{{.}}</p>{{end}}
{{if .Region.LicenseURL}}<p class="credit">Licence: <a href="{{.Region.LicenseURL}}" rel="noreferrer noopener">{{.Region.LicenseURL}}</a></p>{{end}}
</details></section>{{else}}{{with .Season}}<p class="season">{{.}}</p>{{end}}<p class="dim">{{.MonthsNone}}</p>{{end}}{{end}}
<h2>At your feeder</h2>
{{end}}{{end}}`
