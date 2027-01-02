package web

// Seen and heard side by side: the species tiles of Today and the Feeder list,
// and the small words they share. A detection heard counts as a visit does
// (heard.go), so a species only heard is an ordinary tile with a heard pill;
// one still waiting for the owner's yes says so.

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"
)

// tileView is one species on Today or on the Feeder list.
type tileView struct {
	Name, Sci string
	Page      string // the species' own page
	Pic       string // the best picture of a visit, else a reference photo, else ""
	PicLink   string // the visit of the picture; "" for a reference photo
	RefPic    bool   // Pic is a reference photo, not this feeder's
	Seen      int    // visits that counted
	Heard     int    // times heard
	HeardOnly bool   // heard, with no visit (a drawing of sound stands in for a picture)
	Waiting   bool   // its species has no yes yet: these do not count
	Note      string // "up to 6 at once"
	When      string // "last seen 9:20 am", "seen 2 h ago · heard 5 min ago"
	BackAfter int    // on Today: days since it was last seen, 0 when not "back"
	// On the Feeder list.
	Regularity string
	Spark      *sparkline
	Find       string // the names, in lower case, for the find box
	Hidden     bool   // does not match what was asked for

	id                  string
	lastSeen, lastHeard time.Time
}

// last is when the species was last seen or heard.
func (t tileView) last() time.Time {
	if t.lastHeard.After(t.lastSeen) {
		return t.lastHeard
	}
	return t.lastSeen
}

// agoText says how long before now t was, the way a tile says it.
func agoText(t, now time.Time, loc *time.Location) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	case d < 60*24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day ago", "days ago")
	}
	return "on " + t.In(loc).Format("2 Jan 2006")
}

// refPhoto is the first reference photo kept about a species, "" for none. It
// only reads what is kept: nothing is fetched for a tile.
func (s *Server) refPhoto(id string) string {
	if s.About == nil || !s.known(id) {
		return ""
	}
	e, ok := s.About.Get(id)
	if !ok || len(e.INat.Photos) == 0 {
		return ""
	}
	return "/about/photo?" + url.Values{"id": {id}, "photo": {strconv.FormatInt(e.INat.Photos[0].ID, 10)}}.Encode()
}

// seenTile is a species with counted visits.
func (s *Server) seenTile(sp speciesView) tileView {
	t := tileView{id: sp.id, Name: sp.Name, Sci: sp.Sci, Page: sp.Page, Pic: sp.Pic, PicLink: sp.Link, Seen: sp.Visits,
		BackAfter: sp.BackAfter, lastSeen: sp.lastT}
	if sp.MaxCount > 1 {
		t.Note = fmt.Sprintf("up to %d at once", sp.MaxCount)
	}
	return t
}

// heardTile is a species heard and not seen.
func (s *Server) heardTile(h heardView) tileView {
	return tileView{id: h.id, Name: h.Name, Sci: h.Sci, Page: h.Link, Heard: h.N, HeardOnly: true, Waiting: h.Waiting, lastHeard: h.last}
}

// joinHeard puts what was heard into the tiles of the species seen, and adds a
// tile for each species only heard, the most often heard first (the order
// heard comes in). Tiles that count come first, those waiting for a yes after
// them. Tiles with no picture of the feeder get a reference photo when one is
// kept.
func (s *Server) joinHeard(tiles []tileView, heard []heardView) []tileView {
	at := map[string]int{}
	for i, t := range tiles {
		at[t.id] = i
	}
	for _, h := range heard {
		if i, ok := at[h.id]; ok {
			// What counts and what waits are not added together.
			if tiles[i].Waiting == h.Waiting {
				tiles[i].Heard, tiles[i].lastHeard = h.N, h.last
			}
			continue
		}
		tiles = append(tiles, s.heardTile(h))
	}
	sort.SliceStable(tiles, func(i, j int) bool { return !tiles[i].Waiting && tiles[j].Waiting })
	for i := range tiles {
		if tiles[i].Pic == "" {
			if tiles[i].Pic = s.refPhoto(tiles[i].id); tiles[i].Pic != "" {
				tiles[i].RefPic, tiles[i].PicLink = true, ""
			}
		}
	}
	return tiles
}

// tileCSS is the look of the tiles, the pills and the big numbers.
const tileCSS = `
.stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; margin: 16px 0; }
.stat { display: block; background: var(--card); border: 1px solid var(--line); border-radius: 14px; padding: 14px 16px; text-decoration: none; color: var(--text); min-width: 0; }
a.stat:hover { border-color: var(--accent); }
.stat .num { display: block; font-size: 30px; font-weight: 700; line-height: 1.1; font-variant-numeric: tabular-nums; letter-spacing: -.01em; }
.stat .lbl { display: block; font-size: 13px; color: var(--dim); margin-top: 2px; }
.stat .note { display: block; font-size: 12px; color: var(--dim); margin-top: 6px; }
.stat.seen .num { color: var(--seen); }
.stat.heard .num { color: var(--heard); }
.stat.wait .num { color: var(--warn); }
.pills { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; }
.pill { display: inline-flex; align-items: center; gap: 3px; font-size: 12px; font-weight: 600; line-height: 1; padding: 4px 8px; border-radius: 999px; white-space: nowrap; font-variant-numeric: tabular-nums; }
.pill.seen { background: var(--seen-bg); color: var(--seen-text); }
.pill.heard { background: var(--heard-bg); color: var(--heard-text); }
.tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(160px, 1fr)); gap: 12px; }
.tile { position: relative; display: flex; flex-direction: column; background: var(--card); border: 1px solid var(--line); border-radius: 14px; overflow: hidden; min-width: 0; transition: border-color .15s, transform .15s; }
.tile:hover { border-color: var(--accent); }
.tile > a { color: var(--text); text-decoration: none; }
.tile .pic { display: block; position: relative; aspect-ratio: 4 / 3; overflow: hidden; background: var(--pic); }
.tile .pic img, .tile .pic .nopic { position: absolute; inset: 0; width: 100%; height: 100%; }
.tile .pic img { object-fit: cover; display: block; }
.tile .body { display: flex; gap: 6px; flex-direction: column; padding: 10px 12px 12px; flex: 1; }
.tile .name { font-weight: 650; font-size: 14px; line-height: 1.25; }
.tile .sci { font-size: 12px; color: var(--dim); font-style: italic; line-height: 1.25; margin-top: -4px; }
.tile .when { font-size: 12px; color: var(--dim); font-variant-numeric: tabular-nums; }
.flag { position: absolute; left: 8px; top: 8px; font-size: 11px; font-weight: 700; padding: 3px 8px; border-radius: 999px; background: var(--heard-bg); color: var(--heard-text); box-shadow: 0 0 0 1px var(--card); }
.flag.back { left: auto; right: 8px; background: var(--soft); color: var(--accent); }
.flag.wait { background: var(--warn-bg); color: var(--warn); }
.tile.waiting { border-style: dashed; }
.flag.ref { top: auto; bottom: 8px; background: #000a; color: #fff; font-weight: 500; }
.nopic { display: flex; align-items: center; justify-content: center; width: 100%; height: 100%; color: var(--dim); }
.nopic svg { width: 34%; height: auto; opacity: .45; }
.tile.heardonly .nopic { color: var(--heard); }
.spark { display: block; overflow: visible; }
.spark polyline { fill: none; stroke: var(--seen); stroke-width: 1.5; stroke-linejoin: round; }
.spark circle { fill: var(--seen); }
@media (max-width: 719px) {
  .stats { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; margin: 12px 0; }
  .stat { padding: 12px 14px; }
  .stat .num { font-size: 26px; }
  .tiles { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .tile .body { padding: 8px 10px 10px; }
}
`

// tileTmpl draws one tile. The picture leads to the visit it is from, the
// rest to the species' page.
const tileTmpl = `{{define "tile"}}<article class="tile{{if .HeardOnly}} heardonly{{end}}{{if .Waiting}} waiting{{end}}"{{if .Find}} data-find="{{.Find}}"{{end}}{{if .Hidden}} hidden{{end}}>
<a class="pic" href="{{at (or .PicLink .Page)}}"{{if .Pic}}{{else}} aria-hidden="true" tabindex="-1"{{end}}>{{if .Pic}}<img src="{{at .Pic}}" alt="{{if .RefPic}}Reference photo of {{.Name}}{{else}}{{.Name}}{{end}}" loading="lazy">{{else}}<span class="nopic">{{if .HeardOnly}}` + soundIcon + `{{else}}` + birdIcon + `{{end}}</span>{{end}}
{{if .Waiting}}<span class="flag wait">Waiting for your yes</span>{{end}}{{if .BackAfter}}<span class="flag back">Back after {{.BackAfter}} days</span>{{end}}{{if .RefPic}}<span class="flag ref">Reference photo</span>{{end}}</a>
<a class="body" href="{{at .Page}}"><span class="name">{{.Name}}</span>{{if .Sci}}<span class="sci">{{.Sci}}</span>{{end}}
<span class="pills">{{if .Seen}}<span class="pill seen">seen &times; {{.Seen}}</span>{{end}}{{if .Heard}}<span class="pill heard">heard &times; {{.Heard}}</span>{{end}}{{with .Regularity}}<span class="tag">{{.}}</span>{{end}}</span>
{{with .Spark}}<svg class="spark" width="84" height="22" viewBox="0 0 84 22" role="img" aria-label="{{.Label}}"><title>{{.Label}}</title><polyline points="{{.Points}}"/><circle cx="{{.LastX}}" cy="{{.LastY}}" r="2"/></svg>{{end}}
{{if or .When .Note}}<span class="when">{{.When}}{{if and .When .Note}} · {{end}}{{.Note}}</span>{{end}}</a>
</article>{{end}}`

// The two small drawings of a tile with no picture.
const (
	soundIcon = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M4 10v4M8 7v10M12 4v16M16 8v8M20 11v2"/></svg>`
	birdIcon  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true"><path d="M3 14c3 0 5-1 6.5-3.5C11 8 13 6.5 16 6.5c2 0 3.5 1.2 3.5 3l1.5 1-1.6.6C19 14.5 16.5 17 12.5 17.5L9 21l.5-3.8C7 17 4.5 16 3 14z"/><circle cx="16.3" cy="9.2" r=".6" fill="currentColor"/></svg>`
)
