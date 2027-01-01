package web

import (
	"fmt"
	"time"

	"lifercam/internal/stats"
)

// Bar charts drawn as SVG by the page itself: no script, one colour from the
// page's own. Widths are shares of the chart and heights and letters are fixed,
// so the labels stay the same size on a phone and on a computer.

const chartHigh = 80 // the plot's height in pixels; labels go below

type bar struct {
	X, W  string
	Y, H  int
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
}

const chartTmpl = `{{define "chart"}}<svg class="chart" height="98" width="100%" role="img" aria-label="{{.Label}}">
{{range .Night}}<rect class="night" x="{{.X}}" y="0" width="{{.W}}" height="80"/>
{{end}}{{range .Bars}}<rect x="{{.X}}" y="{{.Y}}" width="{{.W}}" height="{{.H}}"><title>{{.Title}}</title></rect>
{{end}}{{range .Suns}}<line class="sunline" x1="{{.X}}" x2="{{.X}}" y1="0" y2="80"><title>{{.Title}}</title></line>
{{end}}<line x1="0" x2="100%" y1="80.5" y2="80.5"/>
{{range .Ticks}}<text x="{{.X}}" y="95" text-anchor="{{.Anchor}}">{{.Text}}</text>
{{end}}</svg><p class="chartnote">{{.Note}}</p>{{end}}`

func share(f float64) string { return fmt.Sprintf("%.2f%%", f*100) }

// newChart draws one bar for each value, from zero; nil when every value is
// zero. names say which slot each bar is; per says what one slot is.
func newChart(label, per string, names []string, values []int) *chart {
	top, total, busiest := 0, 0, 0
	for i, v := range values {
		total += v
		if v > top {
			top, busiest = v, i
		}
	}
	if top == 0 {
		return nil
	}
	n := float64(len(values))
	c := &chart{
		Label: fmt.Sprintf("%s: %s. Most: %s, %s.", label, plural(total, "visit", "visits"), names[busiest], plural(top, "visit", "visits")),
		Note:  fmt.Sprintf("Most in one %s: %s.", per, plural(top, "visit", "visits")),
	}
	for i, v := range values {
		h := v * chartHigh / top
		if v > 0 {
			h = max(h, 1)
		}
		c.Bars = append(c.Bars, bar{
			X: share((float64(i) + 0.1) / n), W: share(0.8 / n), Y: chartHigh - h, H: h,
			Title: names[i] + ": " + plural(v, "visit", "visits"),
		})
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

func hourChart(label string, hours [24]int) *chart {
	names := make([]string, len(hours))
	for h := range names {
		names[h] = hourName(h)
	}
	c := newChart(label, "hour", names, hours[:])
	if c != nil {
		for h := 0; h < len(hours); h += 6 {
			c.tick(h, len(hours), "start", names[h])
		}
	}
	return c
}

func dayChart(label string, days []stats.Count) *chart {
	names, values := make([]string, len(days)), make([]int, len(days))
	for i, d := range days {
		names[i], values[i] = d.Start.Format("Mon 2 Jan"), d.Visits
	}
	c := newChart(label, "day", names, values)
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

func monthChart(label string, months []stats.Count) *chart {
	names, values := make([]string, len(months)), make([]int, len(months))
	for i, m := range months {
		names[i], values[i] = m.Start.Format("Jan 2006"), m.Visits
	}
	c := newChart(label, "month", names, values)
	if c != nil {
		for i := 1; i < len(months); i += 2 {
			c.tick(i, len(months), "middle", months[i].Start.Format("Jan"))
		}
	}
	return c
}
