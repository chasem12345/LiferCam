package web

// The species page's chart of the months: the state's records as bars, what
// happened at this feeder as dots, the present month marked, and a line that
// says when the bird is around.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// presentShare of the busiest month's share makes a month one the bird is
	// around in.
	presentShare = 0.04
	// seasonRecords is the least a state has of a species over the year for
	// anything to be said of its seasons.
	seasonRecords = 30
)

// season says from the state's records when a species is around; "" when some
// month has no counts to go by.
func season(m SpeciesMonths) string {
	if m.Records < seasonRecords {
		return "Too rare in " + m.Area + " to tell when it comes."
	}
	top := 0.0
	for i, v := range m.Share {
		if !m.Has[i] {
			return ""
		}
		top = math.Max(top, v)
	}
	if top <= 0 {
		return ""
	}
	var here [12]bool
	n := 0
	for i, v := range m.Share {
		if here[i] = v >= presentShare*top; here[i] {
			n++
		}
	}
	if n >= 11 {
		return "Here all year"
	}
	// The runs of months, going round the year, each by its first and last.
	var runs [][2]int
	for i := range 12 {
		if !here[i] || here[(i+11)%12] {
			continue
		}
		j := i
		for here[(j+1)%12] {
			j = (j + 1) % 12
		}
		runs = append(runs, [2]int{i, j})
	}
	name := func(i int) string { return time.Month(i + 1).String()[:3] }
	span := func(r [2]int) string {
		if r[0] == r[1] {
			return name(r[0])
		}
		return name(r[0]) + " to " + name(r[1])
	}
	spans := make([]string, len(runs))
	for i, r := range runs {
		spans[i] = span(r)
	}
	switch len(runs) {
	case 1:
		has := func(months ...time.Month) bool {
			for _, mm := range months {
				if here[mm-1] {
					return true
				}
			}
			return false
		}
		summer, winter := has(time.June, time.July), has(time.December, time.January)
		switch {
		case summer && winter:
			return "Here most of the year, " + spans[0]
		case summer:
			return "Summer visitor, " + spans[0]
		case winter:
			return "Winter visitor, " + spans[0]
		}
		return "Passes through, " + spans[0]
	case 2:
		return "Passes through, " + spans[0] + " and " + spans[1]
	}
	return "Comes and goes: " + strings.Join(spans, ", ")
}

// ownMonth is what happened at this feeder in one month of the year, over every
// year.
type ownMonth struct{ Visits, Heard int }

type monthDot struct {
	X     string
	Y     int
	Title string
}

type monthTick struct {
	X, Text string
	Now     bool
}

type monthsChart struct {
	Label, Note string
	Legend      string // of the dots, "" when there are none
	NowX, NowW  string
	NowName     string
	Bars        []bar
	Dots        []monthDot
	Ticks       []monthTick
}

// regionChart draws the twelve months: the state's share of records as bars and
// this feeder's visits and times heard as dots, each on a scale of its own. Nil
// when there is neither.
func regionChart(m SpeciesMonths, own [12]ownMonth, now time.Month) *monthsChart {
	top, best, missing := 0.0, 0, 0
	for i, v := range m.Share {
		if !m.Has[i] {
			missing++
			continue
		}
		if v > top {
			top, best = v, i
		}
	}
	ownTop := 0
	for _, o := range own {
		ownTop = max(ownTop, o.Visits+o.Heard)
	}
	if top <= 0 && ownTop == 0 {
		return nil
	}
	c := &monthsChart{NowX: share(float64(now-1) / 12), NowW: share(1.0 / 12), NowName: now.String()}
	if top > 0 {
		c.Label = fmt.Sprintf("Share of bird records in %s by month. Most: %s, %s.", m.Area, time.Month(best+1), percent(top))
		c.Note = fmt.Sprintf("Each bar is this species' share of all bird records that month. Tallest: %s in %s.", percent(top), time.Month(best+1))
	} else {
		c.Label = "Visits and times heard at this feeder by month."
	}
	if missing > 0 && top > 0 {
		c.Note += " " + plural(missing, "month has", "months have") + " no counts."
	}
	if ownTop > 0 {
		c.Legend = "At this feeder: visits and times heard, all years, on a scale of their own. Most in one month: " + strconv.Itoa(ownTop) + "."
	}
	for i, v := range m.Share {
		month := time.Month(i + 1)
		if top > 0 {
			title := month.String() + ": " + percent(v)
			h := int(math.Round(v / top * chartHigh))
			switch {
			case !m.Has[i]:
				title, h = month.String()+": no counts", 0
			case v > 0:
				h = max(h, 1)
			}
			c.Bars = append(c.Bars, bar{X: share((float64(i) + 0.1) / 12), W: share(0.8 / 12), Y: chartHigh - h, H: h, Title: title})
		}
		if o := own[i]; o.Visits+o.Heard > 0 {
			var said []string
			if o.Visits > 0 {
				said = append(said, plural(o.Visits, "visit", "visits"))
			}
			if o.Heard > 0 {
				said = append(said, "heard "+plural(o.Heard, "time", "times"))
			}
			c.Dots = append(c.Dots, monthDot{X: share((float64(i) + 0.5) / 12), Y: chartHigh - max((o.Visits+o.Heard)*chartHigh/ownTop, 4),
				Title: month.String() + " at this feeder: " + strings.Join(said, ", ")})
		}
		c.Ticks = append(c.Ticks, monthTick{share((float64(i) + 0.5) / 12), month.String()[:1], month == now})
	}
	return c
}

const monthsTmpl = `{{define "months"}}<svg class="chart months" height="98" width="100%" role="img" aria-label="{{.Label}}">
<rect class="now" x="{{.NowX}}" y="0" width="{{.NowW}}" height="98"><title>This month: {{.NowName}}</title></rect>
{{range .Bars}}<rect x="{{.X}}" y="{{.Y}}" width="{{.W}}" height="{{.H}}"><title>{{.Title}}</title></rect>
{{end}}<line x1="0" x2="100%" y1="80.5" y2="80.5"/>
{{range .Dots}}<circle cx="{{.X}}" cy="{{.Y}}" r="4.5"><title>{{.Title}}</title></circle>
{{end}}{{range .Ticks}}<text x="{{.X}}" y="95" text-anchor="middle"{{if .Now}} class="nowname"{{end}}>{{.Text}}</text>
{{end}}</svg>
{{if .Note}}<p class="chartnote">{{if .Bars}}<span class="key barkey"></span>{{end}}{{.Note}}</p>{{end}}
{{if .Legend}}<p class="chartnote"><span class="key dotkey"></span>{{.Legend}}</p>{{end}}
<p class="chartnote"><span class="key nowkey"></span>Shaded: this month.</p>{{end}}`
