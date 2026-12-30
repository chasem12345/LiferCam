package web

// The Settings card for the exact location, put under "Where the feeder is".
const whereTmpl = `{{define "whereExactly"}}{{if .Shown}}<section class="card">
  <h2>Where exactly</h2>
  <form method="post" action="{{at "/settings/where"}}" class="stack" autocomplete="off"><input type="hidden" name="next" value="/settings">
    <label for="latitude">Latitude (optional)</label>
    <input id="latitude" type="text" name="latitude" value="{{.Latitude}}" placeholder="36.154" inputmode="text">
    <label for="longitude">Longitude (optional)</label>
    <input id="longitude" type="text" name="longitude" value="{{.Longitude}}" placeholder="-95.992" inputmode="text">
    <div class="dim">Used for the time of sunrise and sunset, and for nothing else. Decimal degrees; south and west have a minus sign.</div>
    <div class="dim">It is kept on this box only and never sent anywhere. Anyone who can open this page can read it. Left empty, the middle of your state is used.</div>
    <button>Save the location</button>
  </form>
</section>{{end}}{{end}}`

var summaryTmpl = mk("summary", head+`
<style>
.sumform { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-end; margin: 8px 0 12px; }
.sumform label { display: flex; flex-direction: column; font-size: 12px; color: var(--dim); }
.sumform input { font: inherit; min-height: 44px; padding: 8px 10px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); }
.sumtable { width: 100%; font-variant-numeric: tabular-nums; }
.sumtable td, .sumtable th { padding-right: 8px; }
.sumtable th { font-size: 12px; font-weight: 600; color: var(--dim); }
.sumtable td span { display: block; white-space: nowrap; }
.plain { margin: 0; padding-left: 18px; }
.plain li { padding: 3px 0; }
</style>
<h1>Summary</h1>
<div class="dim">{{.Heading}}</div>
{{if .Problem}}<p class="problem" role="alert">{{.Problem}}</p>{{end}}
<div class="row sorts">{{range .Choices}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}">{{.Text}}</a>{{end}}</div>
<form class="sumform" method="get" action="{{at "/summary"}}">
  <label>From<input type="date" name="from" value="{{.FromValue}}" required></label>
  <label>To<input type="date" name="to" value="{{.ToValue}}" required></label>
  <button>Show these dates</button>
</form>
<section class="card"><dl class="facts">
{{range .Facts}}<div><dt>{{.Name}}</dt><dd>{{.Value}}</dd>{{if .Note}}<div class="dim">{{.Note}}</div>{{end}}</div>
{{end}}</dl>{{if .FactsNote}}<p class="chartnote">{{.FactsNote}}</p>{{end}}</section>
{{if .Waiting}}<p>{{.Waiting}} <a href="{{at "/check"}}">Check them</a></p>{{end}}
{{if .New}}<h2>New species</h2>
<ul class="heard">{{range .New}}<li><a href="{{at .Link}}">{{.Name}}</a> <span class="dim">{{.Text}}</span></li>
{{end}}</ul>{{end}}
{{if .Highlights}}<h2>Highlights</h2>
<section class="card"><ul class="plain">{{range .Highlights}}<li>{{.}}</li>
{{end}}</ul></section>{{end}}
{{if .Rows}}<h2>Busiest hours</h2>
<section class="card">{{template "chart" .HourChart}}</section>
{{if .DayChart}}<h2>{{.DayTitle}}</h2>
<section class="card">{{template "chart" .DayChart}}</section>{{end}}
<h2>Species</h2>
<table class="sumtable"><tr><th>Name</th><th>Visits</th>{{if not .One}}<th>Days seen</th>{{end}}<th>First</th><th>Last</th></tr>
{{range .Rows}}<tr><td><a href="{{at .Link}}">{{.Name}}</a></td><td>{{.Visits}}</td>{{if not $.One}}<td>{{.Days}}</td>{{end}}
<td>{{if index .First 0}}<span>{{index .First 0}}</span>{{end}}<span>{{index .First 1}}</span></td>
<td>{{if index .Last 0}}<span>{{index .Last 0}}</span>{{end}}<span>{{index .Last 1}}</span></td></tr>
{{end}}</table>
{{else}}<p class="dim">No visits counted in {{if .One}}this day{{else}}these days{{end}}.</p>{{end}}
<h2>Sunrise and sunset</h2>
{{range .Sun}}<div>{{.}}</div>
{{end}}<p class="dim">{{.SunNote}}</p>
<h2>Dawn chorus</h2>
<p class="dim">{{.DawnIntro}}</p>
{{if .DawnNote}}<p>{{.DawnNote}}</p>{{else}}
<table class="sumtable"><tr><th>Name</th><th>{{if .One}}First heard{{else}}Mornings{{end}}</th><th>{{if .One}}Against sunrise{{else}}Usually first heard{{end}}</th></tr>
{{range .DawnRows}}<tr><td><a href="{{at .Link}}">{{.Name}}</a></td><td>{{.When}}</td><td>{{.Sun}}</td></tr>
{{end}}</table>{{if .DawnMore}}<p class="dim">{{.DawnMore}}</p>{{end}}{{end}}
`+foot)
