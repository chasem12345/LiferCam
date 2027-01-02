package web

// The exact location, a part of the "Where the feeder is" card on Settings.
const whereTmpl = `{{define "whereExactly"}}{{if .Shown}}<div class="sub">
  <h3>Where exactly</h3>
  <form method="post" action="{{at "/settings/where"}}" class="stack" autocomplete="off"><input type="hidden" name="next" value="/settings">
    <label for="latitude">Latitude (optional)</label>
    <input id="latitude" type="text" name="latitude" value="{{.Latitude}}" placeholder="36.154" inputmode="text">
    <label for="longitude">Longitude (optional)</label>
    <input id="longitude" type="text" name="longitude" value="{{.Longitude}}" placeholder="-95.992" inputmode="text">
    <div class="dim">Used for the time of sunrise and sunset, and for nothing else. Decimal degrees; south and west have a minus sign.</div>
    <div class="dim">It is kept on this box only and never sent anywhere. Anyone who can open this page can read it. Left empty, the middle of your state is used.</div>
    <button>Save the location</button>
  </form>
</div>{{end}}{{end}}`

var summaryTmpl = mk("summary", ribbonTmpl+head+`
<style>
.sumform { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-end; margin: 12px 0 0; }
.sumform label { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--dim); }
.sumform input { width: auto; }
.sumtable { width: 100%; font-variant-numeric: tabular-nums; }
.sumtable td, .sumtable th { padding-right: 8px; }
.ribbon { display: block; width: 100%; overflow: hidden; }
.ribbon rect.dawnshade { fill: var(--dawnshade); }
.ribbon line.base { stroke: var(--line); }
.ribbon text { fill: var(--dim); font-size: 11px; }
.key.night { background: var(--night); border: 1px solid var(--line); }
.key.dawn { background: var(--dawnshade); border: 1px solid var(--line); }
.plain { margin: 0; padding-left: 18px; }
.plain li { padding: 4px 0; }
.recap { list-style: none; padding: 0; margin: 0; }
.recap > li { padding: 12px 0; border-top: 1px solid var(--line); }
.recap > li:first-child { border-top: 0; padding-top: 0; }
.recap .top { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
.recap .who { flex: 1 1 200px; min-width: 0; }
.recap .who a { font-weight: 650; text-decoration: none; }
.recap .who a:hover { text-decoration: underline; }
.recap .who i { display: block; font-size: 12px; color: var(--dim); }
.recap .span { font-size: 13px; color: var(--dim); text-align: right; white-space: nowrap; min-width: 150px; }
.recap .ribbon { margin-top: 8px; }
.axis { margin: 0 0 4px; }
.newlist { display: flex; flex-wrap: wrap; gap: 8px; }
.newlist a { display: inline-flex; flex-direction: column; padding: 8px 12px; border-radius: 12px; background: var(--soft); text-decoration: none; color: var(--text); font-weight: 600; }
.newlist a span { font-size: 12px; font-weight: 400; color: var(--dim); }
@media (max-width: 719px) {
  .recap .span { text-align: left; min-width: 0; flex-basis: 100%; }
  .recap .pills { flex-basis: 100%; }
}
</style>
<h1>Summary</h1>
<div class="dim">{{.Heading}}</div>
{{if .Problem}}<p class="problem" role="alert">{{.Problem}}</p>{{end}}
<section class="card" style="margin-top:16px">
<nav class="sorts" aria-label="Days">{{range .Choices}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}"{{if .Current}} aria-current="true"{{end}}>{{.Text}}</a>{{end}}</nav>
<form class="sumform" method="get" action="{{at "/summary"}}">
  <label>From<input type="date" name="from" value="{{.FromValue}}" required></label>
  <label>To<input type="date" name="to" value="{{.ToValue}}" required></label>
  <button>Show these dates</button>
</form></section>
<div class="stats">{{range .Facts}}<div class="stat{{if eq .Name "Visits counted"}} seen{{else if eq .Name "Times heard"}} heard{{end}}"><span class="num">{{.Value}}</span><span class="lbl">{{.Name}}</span>{{if .Note}}<span class="note">{{.Note}}</span>{{end}}</div>
{{end}}</div>
{{if .FactsNote}}<p class="chartnote" style="margin-top:-8px">{{.FactsNote}}</p>{{end}}
{{if .Waiting}}<p>{{.Waiting}} <a href="{{at "/check"}}">Check them</a></p>{{end}}
{{if .New}}<h2>New species</h2>
<div class="newlist">{{range .New}}<a href="{{at .Link}}">{{.Name}}<span>{{.Text}}</span></a>
{{end}}</div>{{end}}
{{if .Highlights}}<h2>Highlights</h2>
<section class="card"><ul class="plain">{{range .Highlights}}<li>{{.}}</li>
{{end}}</ul></section>{{end}}
{{if .Rows}}<h2>Species</h2>
<section class="card">
{{if .Axis}}<p class="chartnote" style="margin:0 0 12px">{{with .Legend}}<span class="legend"><span><i class="key seen"></i>Seen{{if .Heard}} (upper marks){{end}}</span>{{if .Heard}}<span><i class="key heard"></i>Heard (lower marks)</span>{{end}}{{if .Night}}<span><i class="key night"></i>Night</span><span><i class="key dawn"></i>Dawn chorus</span>{{end}}</span>{{end}}</p>
{{with .Axis}}<svg class="ribbon axis" width="100%" height="14" aria-hidden="true">{{range .Ticks}}<text x="{{.X}}" y="11" text-anchor="{{.Anchor}}">{{.Text}}</text>{{end}}</svg>{{end}}{{end}}
<ul class="recap">
{{range .Rows}}<li><div class="top"><span class="who"><a href="{{at .Link}}">{{.Name}}</a>{{if .Sci}}<i>{{.Sci}}</i>{{end}}</span>
<span class="pills">{{if .Visits}}<span class="pill seen">seen &times; {{.Visits}}</span>{{end}}{{if .Heard}}<span class="pill heard">heard &times; {{.Heard}}</span>{{end}}{{if and (not $.One) .Days}}<span class="tag">{{if .Visits}}{{if .Heard}}seen or heard{{else}}seen{{end}}{{else}}heard{{end}} on {{plural .Days "day" "days"}}</span>{{end}}</span>
<span class="span">{{if index .First 0}}{{index .First 0}}, {{end}}{{index .First 1}}{{if ne .First .Last}} to {{if index .Last 0}}{{index .Last 0}}, {{end}}{{index .Last 1}}{{end}}</span></div>
{{with .Ribbon}}{{template "ribbon" .}}{{end}}</li>
{{end}}</ul></section>
{{if .HourChart}}<section class="card"><h2>Busiest hours</h2>{{template "chart" .HourChart}}</section>{{end}}
{{if .DayChart}}<section class="card"><h2>{{.DayTitle}}</h2>{{template "chart" .DayChart}}</section>{{end}}
{{else}}<section class="card"><p class="empty">Nothing seen or heard in {{if .One}}this day{{else}}these days{{end}}.</p></section>{{end}}
<h2>Sunrise and sunset</h2>
<section class="card">{{range .Sun}}<div>{{.}}</div>
{{end}}<p class="chartnote">{{.SunNote}}</p></section>
<h2>Dawn chorus</h2>
<section class="card"><p class="dim" style="margin-top:0">{{.DawnIntro}}</p>
{{if .DawnNote}}<p class="empty">{{.DawnNote}}</p>{{else}}
<table class="sumtable"><tr><th>Name</th><th>{{if .One}}First heard{{else}}Mornings{{end}}</th><th>{{if .One}}Against sunrise{{else}}Usually first heard{{end}}</th></tr>
{{range .DawnRows}}<tr><td><a href="{{at .Link}}">{{.Name}}</a></td><td>{{.When}}</td><td>{{.Sun}}</td></tr>
{{end}}</table>{{if .DawnMore}}<p class="dim">{{.DawnMore}}</p>{{end}}{{end}}</section>
`+foot)
