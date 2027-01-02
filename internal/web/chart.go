package web

import (
	"fmt"
	"strings"
	"time"

	"lifercam/internal/stats"
)

// Bar charts drawn as SVG by the page itself: no script, colours from the
// page's own. Widths are shares of the chart and heights and letters are fixed,
// so the labels stay the same size on a phone and on a computer. A chart of
// birds seen and heard draws two bars a slot, on one scale: blue for visits,
// amber for times heard.

const chartHigh = 80 // the plot's height in pixels; labels go below

type bar struct {
	X, W  string
	Y, H  int
	Class string // "seen" or "heard"
	Title string
}

type tick struct{ X, Anchor, Text string }

type chart struct {
	Label string // says what the chart shows, for those who cannot see it
	Note  string
	Bars  []bar
	Ticks []tick
	Night []span // the hours with no sun, when the sun is known
	Suns  []mark // sunrise and sunset
	// Legend names the colours: set when something was heard.
	Legend bool
}

const chartTmpl = `{{define "chart"}}<svg class="chart" height="98" width="100%" role="img" aria-label="{{.Label}}">
{{range .Night}}<rect class="night" x="{{.X}}" y="0" width="{{.W}}" height="80"/>
{{end}}{{range .Bars}}<rect class="{{.Class}}" x="{{.X}}" y="{{.Y}}" width="{{.W}}" height="{{.H}}" rx="1.5"><title>{{.Title}}</title></rect>
{{end}}{{range .Suns}}<line class="sunline" x1="{{.X}}" x2="{{.X}}" y1="0" y2="80"><title>{{.Title}}</title></line>
{{end}}<line x1="0" x2="100%" y1="80.5" y2="80.5"/>
{{range .Ticks}}<text x="{{.X}}" y="95" text-anchor="{{.Anchor}}">{{.Text}}</text>
{{end}}</svg><p class="chartnote">{{if .Legend}}<span class="legend"><span><i class="key seen"></i>Seen</span><span><i class="key heard"></i>Heard</span>{{if .Suns}}<span><i class="key sun"></i>Sunrise, sunset</span>{{end}}</span>{{end}}{{.Note}}</p>{{end}}`

func share(f float64) string { return fmt.Sprintf("%.2f%%", f*100) }

// newChart draws one bar for each value, from zero; nil when every value is
// zero. names say which slot each bar is; per says what one slot is.
func newChart(label, per string, names []string, values []int) *chart {
	return pairChart(label, per, names, values, nil)
}

// pairChart draws visits and, when heard is not nil, times heard, side by side
// on one scale; nil when every value is zero.
func pairChart(label, per string, names []string, seen, heard []int) *chart {
	top, total, busiest := 0, 0, 0
	for i, v := range seen {
		total += v
		if v > seen[busiest] {
			busiest = i
		}
		top = max(top, v)
	}
	heardTotal, loudest := 0, 0
	for i, v := range heard {
		heardTotal += v
		if v > heard[loudest] {
			loudest = i
		}
		top = max(top, v)
	}
	if top == 0 {
		return nil
	}
	n := float64(len(names))
	c := &chart{Legend: heardTotal > 0}
	var said, most []string
	if total > 0 || heardTotal == 0 {
		said = append(said, plural(total, "visit", "visits"))
		most = append(most, plural(seen[busiest], "visit", "visits"))
	}
	if heardTotal > 0 {
		said = append(said, "heard "+timesText(heardTotal))
		most = append(most, "heard "+timesText(heard[loudest]))
	}
	c.Label = fmt.Sprintf("%s: %s.", label, strings.Join(said, ", "))
	switch {
	case heardTotal == 0:
		c.Label += fmt.Sprintf(" Most: %s, %s.", names[busiest], plural(seen[busiest], "visit", "visits"))
	case total > 0:
		c.Label += fmt.Sprintf(" Most visits: %s, %s.", names[busiest], plural(seen[busiest], "visit", "visits"))
	}
	if heardTotal > 0 {
		c.Label += fmt.Sprintf(" Heard most: %s, %s.", names[loudest], timesText(heard[loudest]))
	}
	c.Note = fmt.Sprintf("Most in one %s: %s.", per, strings.Join(most, ", "))
	height := func(v int) int {
		h := v * chartHigh / top
		if v > 0 {
			h = max(h, 1)
		}
		return h
	}
	pair := heardTotal > 0 // with nothing heard it is a chart of visits alone
	for i := range names {
		x, w := (float64(i)+0.1)/n, 0.8/n
		if pair {
			w = 0.4 / n
		}
		if v := seen[i]; v > 0 || !pair {
			c.Bars = append(c.Bars, bar{X: share(x), W: share(w), Y: chartHigh - height(v), H: height(v), Class: "seen",
				Title: names[i] + ": " + plural(v, "visit", "visits")})
		}
		if pair && heard[i] > 0 {
			c.Bars = append(c.Bars, bar{X: share(x + w), W: share(w), Y: chartHigh - height(heard[i]), H: height(heard[i]), Class: "heard",
				Title: names[i] + ": heard " + timesText(heard[i])})
		}
	}
	return c
}

func (c *chart) tick(i, of int, anchor, text string) {
	at := float64(i)
	switch anchor {
	case "middle":
		at += 0.5
	case "end":
		at++
	}
	c.Ticks = append(c.Ticks, tick{share(at / float64(of)), anchor, text})
}

func hourName(h int) string { return time.Date(2000, 1, 1, h, 0, 0, 0, time.UTC).Format("3 pm") }

// hourChart is the visits and times heard by hour of the day; heard may be nil.
func hourChart(label string, seen [24]int, heard *[24]int) *chart {
	names := make([]string, len(seen))
	for h := range names {
		names[h] = hourName(h)
	}
	var sounds []int
	if heard != nil {
		sounds = heard[:]
	}
	c := pairChart(label, "hour", names, seen[:], sounds)
	if c != nil {
		for h := 0; h < len(seen); h += 6 {
			c.tick(h, len(seen), "start", names[h])
		}
	}
	return c
}

// counts are the numbers of a run of days or months.
func counts(cs []stats.Count) []int {
	out := make([]int, len(cs))
	for i, c := range cs {
		out[i] = c.Visits
	}
	return out
}

// dayChart is the visits per day, with the times heard when heard is not nil
// (the same days).
func dayChart(label string, days, heard []stats.Count) *chart {
	names := make([]string, len(days))
	for i, d := range days {
		names[i] = d.Start.Format("Mon 2 Jan")
	}
	var sounds []int
	if heard != nil {
		sounds = counts(heard)
	}
	c := pairChart(label, "day", names, counts(days), sounds)
	if c != nil {
		// Every seventh day, counted back from today.
		for i := (len(days) - 1) % 7; i < len(days); i += 7 {
			anchor := "start"
			if i == len(days)-1 {
				anchor = "end"
			}
			c.tick(i, len(days), anchor, days[i].Start.Format("2 Jan"))
		}
	}
	return c
}

// monthChart is dayChart by the month.
func monthChart(label string, months, heard []stats.Count) *chart {
	names := make([]string, len(months))
	for i, m := range months {
		names[i] = m.Start.Format("Jan 2006")
	}
	var sounds []int
	if heard != nil {
		sounds = counts(heard)
	}
	c := pairChart(label, "month", names, counts(months), sounds)
	if c != nil {
		for i := 1; i < len(months); i += 2 {
			c.tick(i, len(months), "middle", months[i].Start.Format("Jan"))
		}
	}
	return c
}
