package web

// The day's feed: its visits and its detections heard in one list, newest
// first, with chips for All, Seen and Heard. A detection heard is a card of its
// own, with its sound to play, the picture of the sound and the answers the
// page of the day's sounds (/heard) has.

import (
	"net/url"
	"strconv"
	"time"

	"lifercam/internal/store"
)

// The feed's chips, as ?show= has them.
const (
	feedAll   = ""
	feedSeen  = "seen"
	feedHeard = "heard"
)

// feedItem is one card of the feed: a visit or a detection heard.
type feedItem struct {
	Visit *visitView
	Heard *heardCard
	at    time.Time
}

// heardCard is one detection heard as the feed and the Check page show it.
type heardCard struct {
	ID                       int64
	Species, Name, Sci, Page string
	When, Length, Sure       string
	Camera                   string // the camera or microphone that heard it
	Picture                  string // the picture of the sound, "" with no recording
	Clean, Save              string // the sound to play and to keep, "" with no recording
	Waiting                  bool   // its species has no yes yet
	CanNever                 bool   // the species is one the program knows, so it can be ruled out
	Next                     string
}

func (s *Server) heardCard(h store.HeardRun, waiting bool, layout, next string) heardCard {
	c := heardCard{ID: h.ID, Species: h.Species, Name: s.name(h.Species), Sci: s.sci(h.Species), Page: speciesLink(h.Species),
		When: h.Start.In(s.loc()).Format(layout), Length: dur(h.End.Sub(h.Start)), Sure: pct(h.P) + " sure",
		Camera: h.Camera, Waiting: waiting, CanNever: s.known(h.Species), Next: next}
	if h.SoundFile != "" {
		at := "/heard/sound?n=" + strconv.FormatInt(h.ID, 10)
		c.Picture, c.Clean, c.Save = mediaURL(store.SoundPicture(h.SoundFile)), at, at+"&raw=1&save=1"
	}
	return c
}

// feedShowOf reads the chip asked for.
func feedShowOf(q url.Values) string {
	switch v := q.Get("show"); v {
	case feedSeen, feedHeard:
		return v
	}
	return feedAll
}

// feedChips are the links of the chips: this day with its filters, and
// another chip.
func feedChips(q url.Values, show string) []sortLink {
	var out []sortLink
	for _, c := range [][2]string{{feedAll, "All"}, {feedSeen, "Seen"}, {feedHeard, "Heard"}} {
		u := url.Values{}
		for k, v := range q {
			u[k] = v
		}
		for _, p := range append([]string{"show", "select"}, noticeParams...) {
			u.Del(p)
		}
		if c[0] != feedAll {
			u.Set("show", c[0])
		}
		link := "/"
		if len(u) > 0 {
			link += "?" + u.Encode()
		}
		out = append(out, sortLink{c[1], link, c[0] == show})
	}
	return out
}

// feedEmpty is what an empty feed says.
func feedEmpty(show string, filtered bool) string {
	switch {
	case filtered && show == feedHeard:
		return "Nothing heard on this day matches."
	case filtered:
		return "Nothing on this day matches."
	case show == feedSeen:
		return "No visits on this day."
	case show == feedHeard:
		return "Nothing heard on this day."
	}
	return "Nothing seen or heard on this day."
}

// matchHeard says whether the day's filters keep a detection heard: it has no
// area, and it is never an unknown bird.
func (f dayFilter) matchHeard(h store.HeardRun) bool {
	switch {
	case f.species == "unknown", f.area != "":
		return false
	case f.species != "" && f.species != h.Species:
		return false
	case f.camera != "" && f.camera != h.Camera:
		return false
	}
	return true
}

// dayFeed puts the listed visits (views, made from visits in their order by
// the day page) and the detections heard into one feed, newest first, as the
// chip show says. It also makes the cards of the sounds taken out.
func (s *Server) dayFeed(views []visitView, visits []store.EffVisit, heard dayHeard, f dayFilter, show string, several bool, next string) (feed []feedItem, taken []heardCard) {
	if show != feedHeard {
		j := 0
		for _, e := range visits {
			if e.NotBird || !f.match(e) {
				continue
			}
			if j < len(views) {
				feed = append(feed, feedItem{Visit: &views[j], at: e.Start})
				j++
			}
		}
	}
	if show != feedSeen {
		var cards []feedItem
		for _, h := range heard.detections {
			if f.matchHeard(h) {
				c := s.heardCard(h, !heard.counted[h.Species], clockFmt, next)
				cards = append(cards, feedItem{Heard: &c, at: h.Start})
			}
		}
		feed = mergeFeed(feed, cards)
	}
	for _, h := range heard.taken {
		taken = append(taken, s.heardCard(h, false, clockFmt, next))
	}
	return feed, taken
}

// mergeFeed merges two lists that are each newest first. Of the same moment,
// the visit comes first.
func mergeFeed(a, b []feedItem) []feedItem {
	out := make([]feedItem, 0, len(a)+len(b))
	for len(a) > 0 && len(b) > 0 {
		if b[0].at.After(a[0].at) {
			out, b = append(out, b[0]), b[1:]
		} else {
			out, a = append(out, a[0]), a[1:]
		}
	}
	return append(append(out, a...), b...)
}

// feedCSS is the look of a detection heard in the feed.
const feedCSS = `
.feedchips { margin: 0 0 8px; }
.hcard { border-top: 1px solid var(--line); padding: 10px 0; }
.visits li:first-child.hcard { border-top: 0; }
.hrow { display: grid; grid-template-columns: 80px 1fr auto; gap: 12px; align-items: center; }
.hrow .hpic { display: block; width: 80px; height: 80px; border-radius: 12px; overflow: hidden; background: var(--heard-bg); color: var(--heard); }
.hrow .hpic .nopic { background: transparent; color: var(--heard); }
.hrow .hpic .nopic svg { width: 44%; opacity: .8; }
.hrow .hbody a { color: var(--text); text-decoration: none; }
.hrow .hbody a:hover b { color: var(--accent); }
.hrow .pill { margin-left: 6px; vertical-align: 1px; }
.hcard .spec { display: block; width: 100%; max-width: 640px; height: auto; aspect-ratio: 4 / 1; object-fit: cover; border-radius: 8px; margin: 8px 0 4px; background: var(--pic); }
.hcard audio { display: block; width: 100%; max-width: 640px; height: 40px; }
.hacts { display: flex; flex-wrap: wrap; gap: 8px 16px; align-items: center; margin-top: 6px; font-size: 14px; }
.hacts form { margin: 0; }
.hcard.waiting .hpic { outline: 2px dashed var(--warn); outline-offset: -2px; }
@media (max-width: 719px) {
  .hrow { grid-template-columns: 64px 1fr auto; gap: 10px; }
  .hrow .hpic { width: 64px; height: 64px; }
}
`

// feedTmpl draws one detection heard: "heardcard". The sound is played from
// the page; it is fetched only when asked for.
const feedTmpl = `{{define "heardcard"}}<li class="hcard{{if .Waiting}} waiting{{end}}" id="h{{.ID}}">
<div class="hrow"><a class="hpic" href="{{at .Page}}" tabindex="-1" aria-hidden="true"><span class="nopic">` + soundIcon + `</span></a>
<span class="hbody"><a href="{{at .Page}}"><b>{{.Name}}</b></a><span class="pill heard">heard</span>{{if .Waiting}}<span class="tag wait">waiting for your yes</span>{{end}}
<br><span class="dim">{{.Sure}} · {{.Camera}}</span></span>
<span class="when">{{.When}}<br><span class="dim">{{.Length}}</span></span></div>
{{if .Clean}}<img class="spec" src="{{at .Picture}}" alt="Picture of the sound: {{.Name}}, {{.When}}" width="640" height="160" loading="lazy">
<audio controls preload="none" src="{{at .Clean}}" aria-label="Sound of {{.Name}} at {{.When}}"></audio>{{end}}
<div class="hacts">{{if .Save}}<a href="{{at .Save}}">Save</a>{{else}}<span class="dim">No recording is kept for this one.</span>{{end}}
<form method="post" action="{{at "/heard/notbird"}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}"><button class="btn small">Not this bird</button></form>
{{if .CanNever}}<form method="post" action="{{at "/heard/never"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="next" value="{{.Next}}"><button class="btn small">Never name this here</button></form>{{end}}
</div></li>{{end}}
{{define "takenout"}}<li class="hcard"><div class="hrow"><span class="hpic"><span class="nopic">` + soundIcon + `</span></span>
<span class="hbody"><b>{{.Name}}</b><span class="pill heard">heard</span><br><span class="dim">you said not this bird · {{.Camera}}</span></span>
<span class="when">{{.When}}<br><span class="dim">{{.Length}}</span></span></div>
<div class="hacts"><form method="post" action="{{at "/heard/putback"}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}"><button class="btn small">Put back</button></form></div></li>{{end}}`

// softRefresh reloads the day page now and then, as the refresh of the other
// pages does, but never while a sound is playing or a choice is open.
const softRefresh = `<script>
setInterval(function(){
  var busy=false;
  document.querySelectorAll("audio").forEach(function(a){if(!a.paused)busy=true});
  if(!busy&&!document.querySelector("details[open]")&&!document.querySelector("input:focus"))location.reload();
},20000);
</script>`

// feedHasSound says whether a feed has a sound to play.
func feedHasSound(feed []feedItem) bool {
	for _, f := range feed {
		if f.Heard != nil && f.Heard.Clean != "" {
			return true
		}
	}
	return false
}
