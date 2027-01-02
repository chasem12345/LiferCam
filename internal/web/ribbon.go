package web

// The day ribbons of a one-day summary: for each species a strip from midnight
// to midnight with a mark for every visit and for every sound heard. Every strip
// is as wide as the next, so the same time is at the same place in all of them.

import (
	"fmt"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
	"lifercam/internal/sun"
)

const (
	// ribbonTicks is the most marks a strip draws one by one; with more it
	// shows how thick they were in each quarter of an hour.
	ribbonTicks = 150
	ribbonBins  = 96
	ribbonHigh  = 18
)

type ribbonMark struct {
	X, W, Class, Title string
	Y, H               int
	Opacity            string // "" for solid
}

type ribbon struct {
	Label string
	Night []span
	Dawn  *span
	Suns  []mark
	Marks []ribbonMark
	Ticks []tick // the hours, on the strip that heads them
}

type ribbonLegend struct{ Heard, Night bool }

const ribbonTmpl = `{{define "ribbon"}}<svg class="ribbon" width="100%" height="18" role="img" aria-label="{{.Label}}">
{{range .Night}}<rect class="night" x="{{.X}}" y="0" width="{{.W}}" height="18"/>{{end}}{{with .Dawn}}<rect class="dawnshade" x="{{.X}}" y="0" width="{{.W}}" height="18"/>{{end}}
<line class="base" x1="0" x2="100%" y1="17.5" y2="17.5"/>
{{range .Suns}}<line class="sunline" x1="{{.X}}" x2="{{.X}}" y1="0" y2="18"><title>{{.Title}}</title></line>{{end}}
{{range .Marks}}<rect class="{{.Class}}" x="{{.X}}" y="{{.Y}}" width="{{.W}}" height="{{.H}}"{{if .Opacity}} fill-opacity="{{.Opacity}}"{{end}}><title>{{.Title}}</title></rect>
{{end}}</svg>{{end}}`

// ribbonMarks draws one species' day. lanes says the strip is split, visits
// above and sounds below.
func ribbonMarks(day time.Time, seen, heard []time.Time, lanes bool) []ribbonMark {
	var out []ribbonMark
	crowded := len(seen)+len(heard) > ribbonTicks
	draw := func(times []time.Time, class string, y, h int) {
		if !crowded {
			for _, t := range times {
				t = t.In(day.Location())
				out = append(out, ribbonMark{X: share(clockShare(day, t)), W: "2", Class: class, Y: y, H: h,
					Title: t.Format(clockFmt) + ", " + class})
			}
			return
		}
		var bins [ribbonBins]int
		most := 0
		for _, t := range times {
			i := min(int(clockShare(day, t)*ribbonBins), ribbonBins-1)
			bins[i]++
			most = max(most, bins[i])
		}
		for i, n := range bins {
			if n == 0 {
				continue
			}
			from := time.Date(2000, 1, 1, 0, i*15, 0, 0, time.UTC)
			out = append(out, ribbonMark{X: share(float64(i) / ribbonBins), W: share(1.0 / ribbonBins), Class: class, Y: y, H: h,
				Opacity: fmt.Sprintf("%.2f", 0.25+0.75*float64(n)/float64(most)),
				Title:   fmt.Sprintf("%s to %s: %d %s", from.Format(clockFmt), from.Add(15*time.Minute).Format(clockFmt), n, class)})
		}
	}
	if lanes {
		draw(seen, "seen", 1, 8)
		draw(heard, "heard", 9, 8)
	} else {
		draw(seen, "seen", 2, ribbonHigh-4)
	}
	return out
}

// summaryRibbons gives every species row of a one-day summary its strip. today
// is the sun of that day, nil when the place is not known.
func (s *Server) summaryRibbons(d *summaryData, sm stats.Summary, today *daySun) error {
	if len(d.Rows) == 0 {
		return nil
	}
	end := sm.From.AddDate(0, 0, 1)
	visits, err := s.Store.EffVisits("", sm.From, end)
	if err != nil {
		return err
	}
	seen, heard := map[string][]time.Time{}, map[string][]time.Time{}
	for _, e := range visits {
		if e.Counted {
			seen[e.Species] = append(seen[e.Species], e.Start)
		}
	}
	runs, err := s.Store.HeardRuns("", sm.From, end)
	if err != nil {
		return err
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		return err
	}
	for _, h := range runs {
		if !h.NotBird && fe[h.Species].Answer == store.AnswerYes {
			heard[h.Species] = append(heard[h.Species], h.Start)
		}
	}
	base := ribbon{Night: today.night(), Suns: today.lines()}
	if today != nil && today.kind == sun.Normal {
		dawn, ok := across(clockShare(today.day, today.RiseAt.Add(-stats.DawnBefore)), clockShare(today.day, today.RiseAt.Add(stats.DawnAfter)))
		if ok {
			base.Dawn = &dawn
		}
	}
	d.Legend = ribbonLegend{Heard: sm.Listened, Night: today != nil}
	d.Axis = &ribbon{}
	for h := 0; h < 24; h += 6 {
		d.Axis.Ticks = append(d.Axis.Ticks, tick{share(float64(h) / 24), "start", hourName(h)})
	}
	for i := range d.Rows {
		row := &d.Rows[i]
		r := base
		a, b := seen[row.species], heard[row.species]
		r.Label = fmt.Sprintf("%s through the day: %s", row.Name, plural(len(a), "visit", "visits"))
		if sm.Listened {
			r.Label += fmt.Sprintf(", heard %s", plural(len(b), "time", "times"))
		}
		r.Marks = ribbonMarks(sm.From, a, b, sm.Listened)
		row.Ribbon = &r
	}
	return nil
}
