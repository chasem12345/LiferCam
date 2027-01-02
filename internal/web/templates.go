package web

import "html/template"

// The look follows docs/mockups: LiferList's palette, light and dark, one
// column on a phone (with the sections along the bottom) and a wider page on a
// computer. Seen is blue and heard is amber, everywhere, in both themes. No
// font, picture or script comes from outside.
//
// Spacing keeps to steps of 4 px: 4, 8, 12, 16, 24 and 32.
const css = `
:root { color-scheme: light dark; --bg: #f4f6f3; --card: #ffffff; --text: #1b1f1c; --dim: #586059; --line: #dde2dc;
  --accent: #2f6b4f; --accent-text: #ffffff; --soft: #e3efe7; --warn: #8a5a00; --warn-bg: #fbf0d9; --pic: #e8ece7;
  --night: #24365a1a; --dawnshade: #e0a10026; --sunline: #b07800;
  --seen: #2563b0; --seen-bg: #e1ebf8; --seen-text: #1a4a88;
  --heard: #a35c00; --heard-bg: #fbecd3; --heard-text: #764000;
  --shadow: 0 1px 2px #1b1f1c0f; }
@media (prefers-color-scheme: dark) {
  :root { --bg: #121613; --card: #1b211d; --text: #e6ebe7; --dim: #9aa59d; --line: #2d362f;
    --accent: #7fc29b; --accent-text: #0f1a13; --soft: #1d2b22; --warn: #f0c46a; --warn-bg: #3a2e12; --pic: #242b26;
    --night: #00000066; --dawnshade: #f0c46a26; --sunline: #d9ae55;
    --seen: #6ea8f0; --seen-bg: #1a2b42; --seen-text: #a9cbf6;
    --heard: #e9a948; --heard-bg: #3a2a11; --heard-text: #f4c878;
    --shadow: none; }
}
* { box-sizing: border-box; }
html { -webkit-text-size-adjust: 100%; }
body { margin: 0; background: var(--bg); color: var(--text); font: 15px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
a { color: var(--accent); text-underline-offset: 2px; }
a:hover { text-decoration-thickness: 2px; }
:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; border-radius: 6px; }
img { max-width: 100%; }
h1 { font-size: 24px; margin: 0; line-height: 1.2; letter-spacing: -.01em; }
h2 { font-size: 17px; margin: 24px 0 12px; line-height: 1.3; }
.dim { color: var(--dim); }
.num, time, .when, td { font-variant-numeric: tabular-nums; }
.tabs { position: sticky; top: 0; z-index: 5; display: flex; align-items: stretch; gap: 2px; height: 56px; padding: 0 16px; background: var(--card); border-bottom: 1px solid var(--line); }
.tabs a { position: relative; display: flex; align-items: center; gap: 6px; padding: 0 12px; color: var(--dim); text-decoration: none; font-weight: 500; border-bottom: 2px solid transparent; }
.tabs a:hover { color: var(--text); }
.tabs a.on { color: var(--text); font-weight: 650; border-bottom-color: var(--accent); }
.tabs .brand { gap: 10px; margin-right: 12px; padding-left: 0; color: var(--text); font-weight: 750; font-size: 18px; letter-spacing: -.01em; border-bottom: 0; }
.tabs .brand img { width: 30px; height: 30px; border-radius: 8px; display: block; }
.tabs svg { display: none; }
.badge { display: inline-block; min-width: 20px; padding: 0 6px; margin-left: 6px; border-radius: 10px; background: var(--accent); color: var(--accent-text); font-size: 12px; font-weight: 700; text-align: center; line-height: 20px; }
main { max-width: 1120px; margin: 0 auto; padding: 20px 20px 40px; }
footer { max-width: 1120px; margin: 0 auto; padding: 16px 20px 96px; font-size: 13px; color: var(--dim); border-top: 1px solid var(--line); }
footer a { color: var(--dim); }
.card { background: var(--card); border: 1px solid var(--line); border-radius: 16px; padding: 16px; margin: 0 0 12px; box-shadow: var(--shadow); }
.card h2:first-child, .cardhead h2 { margin: 0 0 12px; font-size: 16px; }
.card h3 { font-size: 15px; margin: 0 0 8px; }
.cardhead { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.cardhead h2, .cardhead h3 { margin: 0; }
.card > .cardhead { margin-bottom: 12px; }
.sub > .cardhead { margin-bottom: 4px; }
.btn, button { font: inherit; font-weight: 500; min-height: 44px; padding: 8px 16px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); cursor: pointer; text-decoration: none; display: inline-flex; align-items: center; justify-content: center; gap: 6px; transition: background-color .15s, border-color .15s; }
.btn:hover, button:hover { background: var(--soft); border-color: var(--accent); }
.btn.primary, button.primary { background: var(--accent); color: var(--accent-text); border-color: var(--accent); font-weight: 600; }
.btn.primary:hover, button.primary:hover { filter: brightness(1.08); }
button.link { border: 0; background: none; color: var(--accent); min-height: 0; padding: 4px 0; text-decoration: underline; }
.btn.small { min-height: 36px; padding: 4px 12px; font-size: 14px; }
.btns { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-start; }
.btns form { margin: 0; }
details > summary { list-style: none; cursor: pointer; }
details > summary::-webkit-details-marker { display: none; }
details.more { flex-basis: 100%; }
details.more[open] > summary { margin-bottom: 8px; }
.choices { display: flex; flex-wrap: wrap; gap: 8px; margin: 8px 0; }
.choices button .p { color: var(--dim); margin-left: 8px; }
input[type=text], input[type=search], input[type=date], select, input[type=password] { font: inherit; min-height: 44px; padding: 8px 12px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); min-width: 0; width: 100%; }
input[type=text], input[type=search] { max-width: 320px; }
select, input[type=password] { max-width: 420px; }
input:hover, select:hover { border-color: var(--dim); }
.row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin: 8px 0; }
.dayhead { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; }
.dayhead .dim { margin-top: 4px; }
.daynav { display: flex; gap: 8px; flex: none; }
.daynav .btn { width: 44px; padding: 0; font-size: 20px; }
.banner { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 16px; border-radius: 16px; background: var(--soft); text-decoration: none; color: var(--text); margin: 12px 0; }
.banner b { color: var(--accent); font-size: 16px; display: block; }
ul.heard { list-style: none; padding: 0; margin: 0; }
ul.heard li { border-bottom: 1px solid var(--line); padding: 8px 0; }
ul.heard li:last-child { border-bottom: 0; }
.rows { list-style: none; padding: 0; margin: 0; }
.rows li { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; padding: 10px 0; border-top: 1px solid var(--line); }
.rows li:first-child { border-top: 0; padding-top: 0; }
.rows .grow { flex: 1 1 auto; min-width: 0; font-weight: 600; }
.rows .grow a { text-decoration: none; }
.rows .grow a:hover { text-decoration: underline; }
.visits { list-style: none; padding: 0; margin: 0; }
.visits li { border-top: 1px solid var(--line); }
.visits li:first-child { border-top: 0; }
.visits a { display: grid; grid-template-columns: 80px 1fr auto; gap: 12px; align-items: center; padding: 10px 0; text-decoration: none; color: var(--text); }
.visits a:hover b { color: var(--accent); }
.visits img, .visits .nopic { width: 80px; height: 80px; object-fit: cover; border-radius: 12px; background: var(--pic); display: block; }
.visits .when { text-align: right; white-space: nowrap; }
.unknown b { font-weight: 500; color: var(--dim); }
.tag { display: inline-block; font-size: 12px; line-height: 18px; border: 1px solid var(--line); border-radius: 999px; padding: 0 8px; margin: 2px 0 0 6px; color: var(--dim); white-space: nowrap; }
.pills .tag { margin: 0; }
.tag.open { color: var(--accent); border-color: var(--accent); }
.tag.wait { color: var(--warn); border-color: var(--warn); background: var(--warn-bg); }
.tag.good { color: var(--accent); background: var(--soft); border-color: var(--accent); }
.hero { width: 100%; max-height: 70vh; object-fit: contain; border-radius: 16px; background: #1b1f1c; display: block; }
.thumbs { display: flex; gap: 8px; overflow-x: auto; margin: 8px 0 12px; }
.thumbs figure { margin: 0; flex: none; text-align: center; font-size: 13px; }
.thumbs img { width: 84px; height: 84px; object-fit: cover; border-radius: 12px; background: var(--pic); flex: none; }
.pics { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; max-width: 420px; margin-bottom: 12px; }
.pics img { width: 100%; aspect-ratio: 1; object-fit: cover; border-radius: 12px; background: var(--pic); display: block; }
.notice { margin: 0 0 12px; }
.notice form { margin: 0; }
.kicker { font-size: 12px; font-weight: 700; color: var(--accent); text-transform: uppercase; letter-spacing: .03em; }
.bigq { font-size: 18px; font-weight: 700; }
.shots { display: flex; flex-wrap: wrap; gap: 12px; }
.shots figure { margin: 0; width: 260px; max-width: 100%; }
.shots img { width: 100%; aspect-ratio: 1; object-fit: cover; border-radius: 12px; display: block; background: var(--pic); }
.shots figcaption { font-size: 12px; color: var(--dim); }
.track { border-top: 1px solid var(--line); padding: 12px 0; }
.sorts { display: flex; gap: 8px; flex-wrap: wrap; }
.sorts .btn { min-height: 40px; padding: 6px 14px; border-radius: 999px; font-size: 14px; }
.sorts .btn.on { background: var(--soft); border-color: var(--accent); color: var(--accent); font-weight: 650; }
.toolbar { display: flex; flex-wrap: wrap; gap: 8px 16px; align-items: center; margin: 16px 0; }
.toolbar form { display: flex; gap: 8px; margin: 0; flex: 1 1 240px; max-width: 420px; }
.toolbar input[type=search] { max-width: none; }
table { border-collapse: collapse; }
td, th { text-align: left; padding: 6px 14px 6px 0; border-bottom: 1px solid var(--line); vertical-align: top; }
th { font-size: 12px; font-weight: 600; color: var(--dim); }
#status, .status { font-size: 13px; color: var(--dim); font-variant-numeric: tabular-nums; }
[hidden] { display: none !important; }
.settings { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; align-items: start; margin-top: 12px; }
.side { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
.side > .card { margin: 0; min-width: 0; }
.settings .card p { margin: 8px 0; }
.sub { border-top: 1px solid var(--line); margin-top: 16px; padding-top: 12px; }
.cam { border-top: 1px solid var(--line); padding: 12px 0; display: flex; flex-wrap: wrap; gap: 12px; justify-content: space-between; align-items: flex-start; }
.camtext { min-width: 0; flex: 1 1 240px; overflow-wrap: anywhere; }
.cam > .btns { flex: 0 1 auto; justify-content: flex-end; }
.cam > .btns > details.more:not([open]) { flex-basis: auto; }
.stack > .btns { align-self: stretch; }
@media (max-width: 899px) {
  .settings { display: flex; flex-direction: column; }
  .side { display: contents; }
}
.stack { display: flex; flex-direction: column; gap: 8px; align-items: flex-start; }
.stack > input[type=text], .stack > select, .stack > input[type=password] { max-width: 420px; }
.stack > .stack, .stack > .card { align-self: stretch; }
.stack > label { margin-top: 4px; }
.stack > label.switch { display: flex; gap: 12px; align-items: center; min-height: 44px; }
.switch input { width: 20px; height: 20px; accent-color: var(--accent); }
.narrow { max-width: 480px; }
.still { width: 100%; max-width: 480px; border-radius: 12px; display: block; }
.problem { color: var(--warn); }
.goodtext { color: var(--accent); }
.chart { display: block; width: 100%; overflow: visible; }
.chart rect { fill: var(--accent); }
.chart rect.seen, .ribbon rect.seen { fill: var(--seen); }
.chart rect.heard, .ribbon rect.heard { fill: var(--heard); }
.chart line { stroke: var(--line); }
.chart text { fill: var(--dim); font-size: 11px; }
.chart rect.night, .ribbon rect.night { fill: var(--night); }
.chart line.sunline, .ribbon line.sunline { stroke: var(--sunline); stroke-dasharray: 3 3; }
.chartnote { font-size: 12px; color: var(--dim); margin: 6px 0 0; }
.legend { display: inline-flex; flex-wrap: wrap; gap: 4px 12px; margin-right: 12px; }
.legend > span { display: inline-flex; align-items: center; gap: 4px; }
.key { display: inline-block; width: 10px; height: 10px; border-radius: 3px; flex: none; }
.key.seen { background: var(--seen); }
.key.heard { background: var(--heard); }
.key.sun { width: 2px; height: 12px; border-radius: 0; background: var(--sunline); }
.chorus { list-style: none; padding: 0; margin: 0; }
.chorus li { display: grid; grid-template-columns: 64px 1fr; column-gap: 12px; align-items: baseline; padding: 8px 0; border-top: 1px solid var(--line); }
.chorus li:first-child { border-top: 0; padding-top: 0; }
.chorus time { white-space: nowrap; font-weight: 600; }
.chorus a { font-weight: 600; text-decoration: none; }
.chorus a:hover { text-decoration: underline; }
.chorus .pill { margin: 0 4px; vertical-align: 1px; }
.facts { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px 16px; margin: 0; }
.facts dt { font-size: 12px; color: var(--dim); }
.facts dd { margin: 2px 0 0; font-weight: 650; font-size: 16px; line-height: 1.3; }
.linkish { color: var(--accent); cursor: pointer; text-decoration: underline; }
.dayflow { display: grid; grid-template-columns: minmax(0, 1fr) minmax(280px, 360px); grid-template-areas: "tiles tiles" "main heard" "main dawn"; grid-template-rows: auto auto 1fr; column-gap: 16px; margin-top: 8px; }
.dayflow > .card { margin: 0 0 12px; }
.f-tiles { grid-area: tiles; margin-bottom: 16px; }
.f-heard { grid-area: heard; align-self: start; }
.f-dawn { grid-area: dawn; align-self: start; }
.f-main { grid-area: main; min-width: 0; }
.heardrows .grow a { margin-right: 4px; }
.heardrows .grow .dim { display: block; font-weight: 400; font-size: 13px; }
.empty { color: var(--dim); margin: 0; }
.more-links { display: flex; flex-wrap: wrap; gap: 8px 16px; font-size: 14px; margin: 16px 0 0; }
.back { display: inline-block; margin: 0 0 12px; text-decoration: none; }
.back:hover { text-decoration: underline; }
` + tileCSS + feedCSS + `
@media (max-width: 899px) {
  .dayflow { display: flex; flex-direction: column; }
  .dayflow > * { align-self: stretch; }
  .f-heard { order: 1; margin-top: 4px; }
  .f-tiles { order: 2; }
  .f-dawn { order: 3; }
  .f-main { order: 4; }
}
@media (max-width: 719px) {
  main { padding: 16px 12px 24px; }
  footer { padding: 16px 12px 96px; }
  h1 { font-size: 22px; }
  .tabs { position: fixed; left: 0; right: 0; bottom: 0; top: auto; height: auto; gap: 0; justify-content: space-around; padding: 4px 2px calc(4px + env(safe-area-inset-bottom)); border-top: 1px solid var(--line); border-bottom: 0; }
  .tabs .brand { display: none; }
  .tabs a { flex: 1 1 0; min-width: 0; flex-direction: column; gap: 2px; padding: 4px 0; font-size: 11px; line-height: 1.2; border-bottom: 0; color: var(--dim); }
  .tabs a.on { color: var(--text); font-weight: 650; }
  .tabs svg { display: block; width: 52px; height: 28px; padding: 2px 14px; border-radius: 14px; }
  .tabs a.on svg { background: var(--soft); color: var(--accent); }
  .tabs .t { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tabs .badge { position: absolute; top: 0; left: calc(50% + 6px); margin: 0; min-width: 18px; padding: 0 5px; font-size: 11px; line-height: 18px; }
  body { padding-bottom: 64px; }
  .visits a { grid-template-columns: 64px 1fr auto; gap: 10px; }
  .visits img, .visits .nopic { width: 64px; height: 64px; }
  .card { padding: 14px; border-radius: 14px; }
  .toolbar { margin: 12px 0; }
  .toolbar form { flex-basis: 100%; max-width: none; }
}
`

const head = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="20">{{end}}
<title>{{.Title}}</title><link rel="icon" href="{{at "/mark.png"}}"><style>` + css + `</style>{{template "deeplink"}}</head><body>
<nav class="tabs" aria-label="Sections"><a class="brand" href="{{at "/"}}"><img src="{{at "/mark.png"}}" alt="" width="30" height="30"><span>LiferCam</span></a>
  <a href="{{at "/"}}"{{if eq .Active "today"}} class="on" aria-current="page"{{end}}>` + iconToday + `<span class="t">Today</span></a>
  <a href="{{at "/live"}}"{{if eq .Active "live"}} class="on" aria-current="page"{{end}}>` + iconLive + `<span class="t">Live</span></a>
  <a href="{{at "/check"}}"{{if eq .Active "check"}} class="on" aria-current="page"{{end}}>` + iconCheck + `<span class="t">Check</span>{{if .CheckN}}<span class="badge">{{.CheckN}}</span>{{end}}</a>
  <a href="{{at "/list"}}"{{if eq .Active "list"}} class="on" aria-current="page"{{end}}>` + iconList + `<span class="t">Feeder list</span></a>
  <a href="{{at "/summary"}}"{{if eq .Active "summary"}} class="on" aria-current="page"{{end}}>` + iconSum + `<span class="t">Summary</span></a>
  <a href="{{at "/settings"}}"{{if eq .Active "settings"}} class="on" aria-current="page"{{end}}>` + iconSet + `<span class="t">Settings</span></a>
</nav>
<main>
{{with .Notice}}<div class="banner notice" role="status"><span>{{.Text}}</span>{{if .ID}}<form method="post" action="{{at (or .Action "/check/undo")}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{$.Next}}"><button>Undo</button></form>{{end}}</div>{{end}}`

const foot = `</main>
<footer><a href="{{at "/label"}}">Label sightings</a> &middot; <a href="{{at "/runs"}}">Bench runs</a> &middot; <a href="{{at "/loose"}}">Sightings that did not become visits</a></footer>
</body></html>`

// markForm is a one-button form that posts to /visit/mark for the visit on show.
var funcs = template.FuncMap{"plural": plural, "timesText": timesText}

func mk(name, text string) *pageTmpl {
	t := template.New(name).Funcs(funcs).Funcs(atFunc(""))
	return &pageTmpl{base: template.Must(template.Must(template.Must(t.Parse(chartTmpl + tileTmpl + statsTmpl + feedTmpl)).Parse(deepLinkTmpl)).Parse(text))}
}

const markForm = `<form method="post" action="{{at "/visit/mark"}}"><input type="hidden" name="run" value="{{.Run}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}">`

// statsTmpl is a row of big numbers.
const statsTmpl = `{{define "bignums"}}<div class="stats">{{range .}}<div class="stat {{.Class}}"><span class="num">{{.Value}}</span><span class="lbl">{{.Label}}</span>{{with .Note}}<span class="note">{{.}}</span>{{end}}</div>{{end}}</div>{{end}}`

var dayTmpl = mk("day", noBoxTmpl+head+`
{{range .NoBoxes}}<section class="card">{{template "nobox" .}}</section>{{end}}
{{if .NoCamera}}<section class="card"><b>No camera yet</b><p><a href="{{at "/settings"}}">Open Settings</a> to say where the feeder is and add a camera.</p></section>{{end}}
<div class="dayhead">
  <div><h1>{{.Day}}</h1>
    <div class="dim">{{.Unknown}} not named{{if .NotBirds}} · {{len .NotBirds}} not a bird{{end}} · <a href="{{at .LooseLink}}">{{.Loose}} not counted</a></div></div>
  <div class="daynav"><a class="btn" href="{{at .PrevLink}}" aria-label="Day before">&lsaquo;</a><a class="btn" href="{{at .NextLink}}" aria-label="Day after">&rsaquo;</a></div>
</div>
{{if .RunNote}}<p class="dim">{{.RunNote}}<a href="{{at "/"}}">Show the day across every live run</a></p>{{end}}
<div class="stats">
  <div class="stat"><span class="num">{{.Detections}}</span><span class="lbl">Detections</span><span class="note">seen and heard, counted</span></div>
  <div class="stat"><span class="num">{{.SpeciesN}}</span><span class="lbl">Species</span>{{if .SpeciesN}}<span class="note">{{.SeenN}} seen, {{.HeardSpeciesN}} heard</span>{{end}}</div>
  <div class="stat seen"><span class="num">{{.Counted}}</span><span class="lbl">Seen</span><span class="note">{{plural .Counted "visit" "visits"}}</span></div>
  <div class="stat heard"><span class="num">{{.HeardN}}</span><span class="lbl">Heard</span><span class="note">{{timesText .HeardN}}</span></div>
  {{if .Waiting}}<a class="stat wait" href="{{at "/check"}}"><span class="num">{{.Waiting}}</span><span class="lbl">Waiting for your yes</span></a>{{else}}<div class="stat"><span class="num">0</span><span class="lbl">Waiting for your yes</span></div>{{end}}
</div>
{{if .Live}}<section class="card"><b>Here now</b>
  <div>{{if .HereNames}}{{.HereNames}}{{else}}No bird at the feeder right now.{{end}}</div>
  {{range .HereLines}}<div class="status">{{.}}</div>{{end}}</section>{{end}}
{{if .CheckN}}<a class="banner" href="{{at "/check"}}"><span><b>{{.CheckN}} to check</b>
  {{if .CheckNew}}{{plural .CheckNew "species" "species"}} new to the feeder{{end}}{{if and .CheckNew .CheckDoubtful}}, {{end}}{{if .CheckDoubtful}}{{plural .CheckDoubtful "doubtful name" "doubtful names"}}{{end}}</span><span aria-hidden="true">&rsaquo;</span></a>{{end}}
{{template "cameras" .}}
{{with .Highlights}}<section class="card" aria-label="Highlights"><dl class="facts">
{{range .}}<div><dt>{{.Name}}</dt><dd>{{.Value}}</dd>{{if .Note}}<div class="dim">{{.Note}}</div>{{end}}</div>
{{end}}</dl></section>{{end}}
<div class="dayflow">
{{if .Tiles}}<div class="f-tiles">
<h2>Species today</h2>
<div class="tiles">{{range .Tiles}}{{template "tile" .}}{{end}}</div>
</div>{{end}}
{{if or .HeardLink .Listening}}<section class="card f-heard"><div class="cardhead"><h2>Heard</h2>{{if .HeardN}}<span class="pill heard">heard &times; {{.HeardN}}</span>{{end}}</div>
{{if .Heard}}<ul class="rows heardrows">{{range .Heard}}<li><span class="grow"><a href="{{at .Link}}">{{.Name}}</a> <span class="pill heard">&times; {{.N}}</span>{{if .Waiting}}<span class="tag wait">waiting for your yes</span>{{end}}<span class="dim">last at {{.Last}}</span></span><a class="btn small" href="{{at .Listen}}">Listen</a></li>
{{end}}</ul>{{else}}<p class="empty">Nothing heard on this day.</p>{{end}}
{{if .HeardLink}}<p class="chartnote"><a href="{{at .HeardLink}}">The sounds of this day</a></p>{{end}}</section>{{end}}
{{with .Dawn}}<section class="card f-dawn"><h2>Dawn chorus</h2>
{{if .Rows}}<ul class="chorus">{{range .Rows}}<li><time>{{.Time}}</time><span><a href="{{at .Link}}">{{.Name}}</a><span class="pill {{.How}}">{{.How}}</span><span class="dim">{{.Sun}}</span></span></li>
{{end}}</ul>{{else}}<p class="empty">{{.Note}}</p>{{end}}
<p class="chartnote"><a href="{{at .SummaryLink}}">{{if .More}}{{.More}} more in the summary of this day{{else}}Summary of this day{{end}}</a></p></section>{{end}}
<div class="f-main">
<section class="card"><h2>{{.ChartTitle}}</h2>
{{if .Chart}}{{template "chart" .Chart}}{{else}}<p class="empty">Nothing seen or heard yet.{{if .Visits}} Only visits that counted are shown here.{{end}}</p>{{end}}</section>
<section class="card">{{template "daylist" .}}</section>
</div>
</div>
<div class="more-links"><a href="{{at .LooseLink}}">{{.Loose}} not counted</a><a href="{{at .FileLink}}">Save this day as a file</a></div>
{{if and .NotBirds (not .Sel.On)}}<details class="card" style="margin-top:16px"><summary class="linkish">Not a bird ({{len .NotBirds}})</summary>
<ul class="visits">{{range .NotBirds}}<li class="unknown"><a href="{{at .Link}}">
  {{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Name}}</b><br><span class="dim">you said not a bird</span></span><span class="when">{{.Start}}</span></a></li>{{end}}</ul></details>{{end}}
{{if and .TakenOut (not .Sel.On)}}<details class="card" style="margin-top:16px"><summary class="linkish">Sounds taken out ({{len .TakenOut}})</summary>
<ul class="visits">{{range .TakenOut}}{{template "takenout" .}}{{end}}</ul></details>{{end}}
{{if .SoftRefresh}}`+softRefresh+`{{end}}
`+foot+dayListTmpl+camerasTmpl)

var visitTmpl = mk("visit", head+`
<p><a href="{{at .Back}}">&lsaquo; Back to the day</a></p>
{{if .Clip}}{{template "clip" .}}{{end}}
{{if .Big}}<a href="{{at .Big}}"><img class="hero" src="{{at .Big}}" alt="{{.V.Name}}"></a>{{end}}
{{if .Pics}}<div class="thumbs">{{range .Pics}}<figure><a href="{{at .Pic}}"><img src="{{at .Pic}}" alt="" loading="lazy"></a><a href="{{at .Pic}}" download="{{.Save}}">Save</a></figure>{{end}}</div>{{end}}
<h1>{{if .SpeciesLink}}<a href="{{at .SpeciesLink}}">{{.V.Name}}</a>{{else}}{{.V.Name}}{{end}}</h1>
<div class="dim">{{if .V.Sci}}<i>{{.V.Sci}}</i>{{end}}{{if .V.Sure}}{{if .V.Sci}} · {{end}}{{.V.Sure}}{{end}}</div>
<p>{{.When}} for {{.V.Length}}{{if gt .V.Count 1}} · up to {{.V.Count}} at once{{end}}{{if .ShowCamera}} · {{.V.Camera}}{{end}}{{if .V.Area}} · At the {{.V.Area}}{{end}}
 {{if .V.Open}}<span class="tag open">here now</span>{{end}}{{range .V.Tags}}<span class="tag {{.Class}}">{{.Text}}</span>{{end}}</p>
{{if .V.Sub}}<p class="dim">{{.V.Sub}}</p>{{end}}
{{if .Heard}}<p>Heard during this visit: {{.Heard}}.</p>
<p><a href="{{at .HeardLink}}">Listen to the day's sounds</a></p>{{end}}
<form method="post" action="{{at "/visit/keep"}}"><input type="hidden" name="run" value="{{.Run}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}">
{{if .Kept}}<button name="keep" value="no">Stop keeping</button>
<div class="dim">Kept. <a href="{{at "/kept"}}">See all kept visits</a></div>{{else}}<button name="keep" value="yes">Keep for good</button>
<div class="dim">A kept visit never has its pictures or clip cleared.</div>{{end}}</form>
{{if .Guesses}}<p class="dim">Other guesses: {{range $i, $g := .Guesses}}{{if $i}}, {{end}}{{$g.Name}} {{$g.P}}{{end}}</p>{{end}}
<section class="card"><h2 style="margin-top:0">Is the name right?</h2>
{{if .MarkText}}<p>{{.MarkText}}</p>{{end}}
<div class="btns">
  {{if .CanRight}}`+markForm+`<input type="hidden" name="verdict" value="right"><button class="primary">Right</button></form>{{end}}
  <details class="more"><summary class="btn">Wrong</summary>
    `+markForm+`<input type="hidden" name="verdict" value="renamed">
      {{if .NamesURL}}<div class="row"><input type="text" name="typed" list="names" placeholder="Type a bird name" autocomplete="off" aria-label="Type a bird name">
        <button name="to" value="typed">Use this name</button></div>{{end}}
      {{if .Guesses}}<div class="dim">or one of the next guesses</div>
      <div class="choices">{{range .Guesses}}<button name="to" value="{{.ID}}">{{.Name}}<span class="p">{{.P}}</span></button>{{end}}</div>{{end}}
      <button name="to" value="unknown">I do not know what it is</button>
    </form>
  </details>
  `+markForm+`<input type="hidden" name="verdict" value="notbird"><button>Not a bird</button></form>
</div>
{{if .HasMark}}<p>`+markForm+`<button class="link" formaction="{{at "/visit/clear"}}">Clear my mark</button></form></p>{{end}}
{{if .NamesURL}}<datalist id="names"></datalist><script src="{{at .NamesURL}}" defer></script>{{end}}
</section>
{{if .Kept}}<p class="dim">To delete this visit, stop keeping it first.</p>{{end}}{{if .CanDelete}}<form method="post" action="{{at "/visits/bulk"}}"><input type="hidden" name="v" value="{{.V.Pick}}"><input type="hidden" name="next" value="{{.Back}}">
<p><button name="do" value="delete" class="danger">Delete this visit</button></p></form><style>.danger { color: #b3261e; } @media (prefers-color-scheme: dark) { .danger { color: #ff9e95; } }</style>{{end}}
<details><summary>How it was named</summary>
{{range .Tracks}}
<div class="track">
  <p><b>Sighting {{.ID}}</b>: {{.Verdict}} · from {{.Start}} for {{.Length}} · found in {{.Hits}} frames · best finder score {{.MaxScore}}{{if .Note}} · {{.Note}}{{end}}</p>
  {{if .Guesses}}<p class="dim">{{range $i, $g := .Guesses}}{{if $i}}, {{end}}{{$g}}{{end}}</p>{{end}}
  <div class="shots">{{range .Shots}}<figure><a href="{{at .Pic}}"><img src="{{at .Pic}}" alt="" loading="lazy"></a>
    <figcaption>{{.Time}} · bird {{.Size}} · finder {{.Score}} · sharpness {{.Sharp}} · mark {{.Qual}} · <a href="{{at .Pic}}" download="{{.Save}}">Save</a></figcaption></figure>{{end}}</div>
</div>
{{end}}
</details>
`+foot+clipTmpl)

var checkTmpl = mk("check", head+`
<h1>Check</h1>
<p><a href="{{at "/label"}}">Label a sample of sightings</a></p>
{{if .Cards}}<p class="dim">{{.Waiting}}</p>{{end}}
{{range .Cards}}
<section class="card">
  {{if .Pics}}<div class="pics">{{range .Pics}}<a href="{{at .Link}}"><img src="{{at .Src}}" alt="" loading="lazy"></a>{{end}}</div>{{end}}
    <div>
      <div class="kicker">{{.Title}}</div>
      <div class="bigq">{{.Why}}</div>
      <div class="dim">{{if .Sci}}<i>{{.Sci}}</i> · {{end}}{{.Sure}}{{if .NextGuess}} · {{.NextGuess}}{{end}}</div>
      <div class="dim">{{.Visits}} · {{.When}}</div>
    </div>
  {{if .Sounds}}<div class="csounds">{{range .Sounds}}<figure>{{if .Clean}}<img class="spec" src="{{at .Picture}}" alt="Picture of the sound: {{.Name}}, {{.When}}" width="640" height="160" loading="lazy">
    <audio controls preload="none" src="{{at .Clean}}" aria-label="Sound of {{.Name}} at {{.When}}"></audio>{{end}}
    <figcaption class="dim"><span class="pill heard">heard</span> {{.When}} · {{.Sure}} · {{.Camera}}</figcaption></figure>{{end}}</div>{{else if eq .Kind "heard"}}<p class="dim">No recording of it is kept.</p>{{end}}
  <div class="btns" style="margin-top:10px">
    <form method="post" action="{{at "/check/yes"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="kind" value="{{.Kind}}"><input type="hidden" name="next" value="{{$.Next}}">
      <button class="primary">Yes, it comes here</button></form>
    {{if eq .Kind "heard"}}<details class="more"><summary class="btn">No, it was not&hellip;</summary>
      <form method="post" action="{{at "/check/no"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="kind" value="{{.Kind}}"><input type="hidden" name="next" value="{{$.Next}}">
        <div class="row"><button>Not this bird: take its sounds out</button></div>
        <label class="row"><input type="checkbox" name="never" value="1"> Never name {{.Name}} here</label>
        <div class="dim">This takes out every sound of {{.Name}} heard so far, on any day. They stay on the page of the day's sounds, where you can put them back.</div>
      </form>
    </details>{{else}}<details class="more"><summary class="btn">No, it was&hellip;</summary>
      <form method="post" action="{{at "/check/no"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="kind" value="{{.Kind}}"><input type="hidden" name="next" value="{{$.Next}}">
        {{if $.NamesURL}}<div class="row"><input type="text" name="typed" list="names" placeholder="Type a bird name" autocomplete="off" aria-label="Type a bird name">
          <button name="to" value="typed">Use this name</button></div>{{end}}
        {{if .Guesses}}<div class="dim">or one of the next guesses</div>
        <div class="choices">{{range .Guesses}}<button name="to" value="{{.ID}}">{{.Name}}<span class="p">{{.P}}</span></button>{{end}}</div>{{end}}
        <div class="row"><button name="to" value="unknown">I do not know what it is</button></div>
        <label class="row"><input type="checkbox" name="never" value="1"> Never name {{.Name}} here</label>
        <div class="dim">This changes every visit of {{.Name}} you have not marked yourself, on any day.{{if .Sounds}} Its sounds keep waiting for their own answer, unless you tick Never.{{end}}</div>
      </form>
    </details>{{end}}
  </div>
</section>
{{else}}<p>Nothing is waiting for your check.</p>{{end}}
{{if and .Cards .NamesURL}}<datalist id="names"></datalist><script src="{{at .NamesURL}}" defer></script>{{end}}
<style>
.csounds { display: grid; gap: 12px; margin: 12px 0 0; max-width: 640px; }
.csounds figure { margin: 0; }
.csounds .spec { display: block; width: 100%; height: auto; aspect-ratio: 4 / 1; object-fit: cover; border-radius: 8px; background: var(--pic); margin-bottom: 4px; }
.csounds audio { display: block; width: 100%; height: 40px; }
.csounds figcaption { margin-top: 2px; font-size: 13px; }
</style>
`+foot)

var listTmpl = mk("list", head+`
<div class="dayhead"><div><h1>Feeder list</h1>
<div class="dim">{{plural .Total "species" "species"}} on the list{{if .Total}}: {{.Seen}} seen{{if .HeardOnly}}, {{.HeardOnly}} only heard{{end}}{{end}}.{{if .Waiting}} <a href="{{at "/check"}}">{{.Waiting}} waiting for your check.</a>{{end}}</div></div>
<div class="btns"><a class="btn small" href="{{at "/kept"}}">Kept visits</a>{{if .Total}}<a class="btn small" href="{{at "/list.csv"}}">Save as a file</a>{{end}}</div></div>
<div class="toolbar">
  <nav class="sorts" aria-label="Show">{{range .ShowLinks}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}"{{if .Current}} aria-current="true"{{end}}>{{.Text}}</a>{{end}}</nav>
  <nav class="sorts" aria-label="Sort">{{range .SortLinks}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}"{{if .Current}} aria-current="true"{{end}}>{{.Text}}</a>{{end}}</nav>
  <form method="get" action="{{at "/list"}}"><input type="hidden" name="sort" value="{{.Sort}}">{{if .Show}}<input type="hidden" name="show" value="{{.Show}}">{{end}}
    <input type="search" id="find" name="q" value="{{.Q}}" autocomplete="off" placeholder="Find a species" aria-label="Find a species"><button>Find</button></form>
</div>
<div class="tiles">{{range .Species}}{{template "tile" .}}{{end}}</div>
{{if .Species}}<p class="empty" id="nomatch"{{if .Shown}} hidden{{end}}>No species matches that.</p>{{else if .Total}}<p class="empty">No species is {{.Show}} yet.</p>{{else}}<p class="empty">No species has counted yet.</p>{{end}}
<p class="chartnote">A species is on the list once you said yes to it, seen or heard. Seen counts the visits that counted, heard the times it was heard and counted: a bird named from sound alone, a detection as a visit is.</p>
{{if .RuledOut}}<h2>Ruled out</h2>
<p class="dim">These are never named here. A visit of one shows as an unknown bird unless you marked it yourself.</p>
<section class="card"><ul class="rows">{{range .RuledOut}}<li><span class="grow">{{.Name}} <span class="dim" style="font-weight:400"><i>{{.Sci}}</i> · ruled out {{.When}}</span></span>
  <form method="post" action="{{at "/list/undo"}}" style="margin:0"><input type="hidden" name="species" value="{{.ID}}"><input type="hidden" name="next" value="{{$.Next}}"><button class="small btn">Undo</button></form></li>
{{end}}</ul></section>{{end}}
`+listScript+foot)

var speciesTmpl = mk("species", aboutTmpl+head+`
<a class="back" href="{{at "/list"}}">&lsaquo; Feeder list</a>
<section class="card spcard">
{{if .Pic}}<a class="sppic" href="{{at (or .PicLink .Pic)}}"><img src="{{at .Pic}}" alt="{{if .RefPic}}Reference photo of {{.Name}}{{else}}{{.Name}} at this feeder{{end}}">{{if .RefPic}}<span class="flag ref">Reference photo</span>{{end}}</a>{{else}}<span class="sppic"><span class="nopic">`+birdIcon+`</span></span>{{end}}
<div class="sptext">
  <h1>{{.Name}}</h1>
  <div class="spsci">{{if .Sci}}<i>{{.Sci}}</i>{{end}}{{if .Regularity}}<span class="tag good">{{.Regularity}}</span>{{end}}</div>
  {{with .Typical}}<p class="typical">{{.}}</p>{{end}}
  {{if .Numbers}}<dl class="spnums">{{range .Numbers}}<div><dd{{with .Class}} class="{{.}}"{{end}}{{with .Note}} title="{{.}}"{{end}}>{{.Value}}</dd><dt>{{.Label}}</dt>{{with .Note}}<div class="spnote">{{.}}</div>{{end}}</div>{{end}}</dl>{{end}}
  <div class="pills">{{if .Visits}}<span class="pill seen">Seen &times; {{.Visits}}</span>{{end}}{{if .HeardN}}<span class="pill heard">Heard &times; {{.HeardN}}</span>{{end}}{{if .HeardWaiting}}<a class="tag wait" href="{{at "/check"}}">waiting for your yes</a>{{end}}{{if not .Visits}}<span class="dim">No visits yet.{{if .HeardN}} Heard only.{{end}}</span>{{end}}</div>
  {{if .Share}}<p class="chartnote">{{.Share}}</p>{{end}}
</div>
</section>
<style>
.spcard { display: grid; grid-template-columns: 280px 1fr; gap: 20px; align-items: start; }
.sppic { position: relative; display: block; aspect-ratio: 4 / 3; border-radius: 12px; overflow: hidden; background: var(--pic); }
.sppic img { width: 100%; height: 100%; object-fit: cover; display: block; }
.spsci { color: var(--dim); margin-top: 2px; }
.spsci .tag { vertical-align: 1px; }
.typical { margin: 8px 0 0; }
.spnums { display: grid; grid-template-columns: repeat(auto-fill, minmax(120px, 1fr)); gap: 12px 16px; margin: 16px 0 12px; }
.spnums dd { margin: 0; font-size: 22px; font-weight: 700; line-height: 1.15; font-variant-numeric: tabular-nums; letter-spacing: -.01em; }
.spnums dd.seen { color: var(--seen); }
.spnums dd.heard { color: var(--heard); }
.spnums dt { font-size: 12px; color: var(--dim); margin-top: 2px; }
.spnote { font-size: 11px; color: var(--dim); }
@media (max-width: 719px) {
  .spcard { grid-template-columns: 1fr; gap: 12px; }
  .spnums { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .spnums dd { font-size: 20px; }
}
</style>
{{template "about" .About}}
{{range .Charts}}<section class="card"><h2>{{.Heading}}</h2>
{{if .Chart}}{{template "chart" .Chart}}{{else}}<p class="empty">{{.Empty}}</p>{{end}}</section>
{{end}}
{{if .Newest}}<h2>Newest visits</h2>
<section class="card"><ul class="visits">
{{range .Newest}}<li><a href="{{at .Link}}">
  {{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Date}}</b>{{if gt .Count 1}}<span class="tag">{{.Count}} at once</span>{{end}}{{if .Open}}<span class="tag open">here now</span>{{end}}{{range .Tags}}<span class="tag {{.Class}}">{{.Text}}</span>{{end}}<br><span class="dim">{{.Sure}}</span></span>
  <span class="when">{{.Start}}<br><span class="dim">{{.Length}}</span></span>
</a></li>
{{end}}</ul></section>{{end}}
{{if or .Sounds .Never}}<h2>Sounds</h2>
{{range .Sounds}}{{template "sound" .}}{{else}}<p class="dim">No recording is kept.</p>{{end}}
{{with .Never}}{{template "never" .}}{{end}}
{{template "players"}}{{end}}
`+foot+soundBlocks)

var looseTmpl = mk("loose", head+`
<h1>Not counted</h1><p class="dim">{{.Day}} · <a href="{{at .Back}}">&lsaquo; back to the day</a></p>
<p class="dim">Sightings that did not become part of a visit: too short or too weak to trust, or something that never moved.</p>
{{range .Tracks}}
<div class="track">
  <p><b>Sighting {{.ID}}</b>: {{.Verdict}} · from {{.Start}} for {{.Length}} · found in {{.Hits}} frames · best finder score {{.MaxScore}}{{if .Note}} · {{.Note}}{{end}}</p>
  {{if .Guesses}}<p class="dim">{{range $i, $g := .Guesses}}{{if $i}}, {{end}}{{$g}}{{end}}</p>{{end}}
  <div class="shots">{{range .Shots}}<figure><a href="{{at .Pic}}"><img src="{{at .Pic}}" alt="" loading="lazy"></a>
    <figcaption>{{.Time}} · bird {{.Size}} · finder {{.Score}} · sharpness {{.Sharp}} · mark {{.Qual}}</figcaption></figure>{{end}}</div>
</div>
{{else}}<p>None.</p>{{end}}
`+foot)

var runsTmpl = mk("runs", head+`
<h1>Runs</h1><p class="dim">Every start of the program. A bench replay is shown by itself; live runs are shown together, by day, on Today.</p>
<table><tr><th>Run</th><th>Kind</th><th>Watched</th><th>Started</th><th>Ended</th><th>Visits</th><th>Sightings</th></tr>
{{range .Runs}}<tr><td><a href="{{at .Link}}">{{.ID}}</a>{{if .Active}} <span class="tag open">running now</span>{{end}}</td>
<td>{{.Mode}}</td><td>{{.Source}}</td><td>{{.Started}}</td><td>{{.Ended}}</td><td>{{.Visits}}</td><td>{{.Tracks}}</td></tr>
{{end}}</table>
`+foot)

var refuseTmpl = mk("refuse", head+`
<h1>That did not work</h1>
<p>{{.Msg}}</p>
<p><a class="btn" href="{{at .Back}}">Go back</a></p>
`+foot)

var emptyTmpl = mk("empty", noBoxTmpl+head+`
<h1>LiferCam</h1><p>Nothing has been recorded yet.</p>
{{range .NoBoxes}}<section class="card">{{template "nobox" .}}</section>{{end}}
{{if .NoCamera}}<section class="card"><b>No camera yet</b><p><a href="{{at "/settings"}}">Open Settings</a> to say where the feeder is and add a camera.</p></section>{{end}}
`+foot)
