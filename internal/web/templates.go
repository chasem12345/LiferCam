package web

import "html/template"

// The look follows docs/mockups: LiferList's palette, light and dark, one
// column on a phone (with the sections along the bottom) and a wider page on a
// computer. No font, picture or script comes from outside.
const css = `
:root { color-scheme: light dark; --bg: #f4f6f3; --card: #ffffff; --text: #1b1f1c; --dim: #5b635d; --line: #dde2dc;
  --accent: #2f6b4f; --accent-text: #ffffff; --soft: #e3efe7; --warn: #8a5a00; --warn-bg: #fbf0d9; --pic: #0001;
  --night: #24365a1a; --dawnshade: #e0a10026; --sunline: #b07800; --heard: #6a4fc0; }
@media (prefers-color-scheme: dark) {
  :root { --bg: #121613; --card: #1b211d; --text: #e6ebe7; --dim: #9aa59d; --line: #2d362f;
    --accent: #7fc29b; --accent-text: #0f1a13; --soft: #1d2b22; --warn: #f0c46a; --warn-bg: #3a2e12; --pic: #fff1;
    --night: #00000066; --dawnshade: #f0c46a26; --sunline: #d9ae55; --heard: #b7a2f5; }
}
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--text); font: 15px/1.45 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
a { color: var(--accent); }
h1 { font-size: 22px; margin: 0; line-height: 1.2; }
h2 { font-size: 16px; margin: 22px 0 8px; }
.dim { color: var(--dim); }
.tabs { display: flex; align-items: center; gap: 4px 18px; padding: 10px 16px; background: var(--card); border-bottom: 1px solid var(--line); }
.tabs .brand { font-weight: 700; font-size: 18px; margin-right: 12px; }
.tabs a { text-decoration: none; color: var(--text); padding: 8px 4px; border-bottom: 2px solid transparent; }
.tabs a.on { border-bottom-color: var(--accent); font-weight: 600; }
.badge { display: inline-block; min-width: 20px; padding: 0 6px; margin-left: 6px; border-radius: 10px; background: var(--accent); color: var(--accent-text); font-size: 12px; font-weight: 700; text-align: center; }
main { max-width: 1100px; margin: 0 auto; padding: 14px 16px 40px; }
footer { max-width: 1100px; margin: 0 auto; padding: 0 16px 90px; font-size: 13px; color: var(--dim); }
.card { background: var(--card); border: 1px solid var(--line); border-radius: 14px; padding: 12px 14px; margin: 0 0 12px; }
.btn, button { font: inherit; min-height: 44px; padding: 8px 16px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); cursor: pointer; text-decoration: none; display: inline-flex; align-items: center; justify-content: center; }
.btn.primary, button.primary { background: var(--accent); color: var(--accent-text); border-color: var(--accent); font-weight: 600; }
button.link { border: 0; background: none; color: var(--accent); min-height: 0; padding: 4px 0; text-decoration: underline; }
.btns { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-start; }
.btns form { margin: 0; }
details > summary { list-style: none; }
details > summary::-webkit-details-marker { display: none; }
details.more { flex-basis: 100%; }
details.more[open] > summary { margin-bottom: 8px; }
.choices { display: flex; flex-wrap: wrap; gap: 8px; margin: 8px 0; }
.choices button .p { color: var(--dim); margin-left: 8px; }
input[type=text], input[type=search] { font: inherit; min-height: 44px; padding: 8px 12px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); min-width: 0; width: 100%; max-width: 320px; }
.row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin: 8px 0; }
.dayhead { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.daynav { display: flex; gap: 6px; }
.daynav .btn { width: 44px; padding: 0; font-size: 20px; }
.banner { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 12px 14px; border-radius: 14px; background: var(--soft); text-decoration: none; color: var(--text); margin: 12px 0; }
.banner b { color: var(--accent); font-size: 16px; display: block; }
.species { display: grid; grid-template-columns: repeat(auto-fill, minmax(130px, 1fr)); gap: 12px; }
.species a { display: block; text-decoration: none; color: var(--text); }
.species img, .species .nopic { width: 100%; aspect-ratio: 1; object-fit: cover; border-radius: 12px; display: block; background: var(--pic); }
.species b { display: block; font-size: 13px; line-height: 1.25; margin-top: 4px; }
.species span { font-size: 12px; color: var(--dim); }
.heard { list-style: none; padding: 0; margin: 0; }
.heard li { border-bottom: 1px solid var(--line); padding: 6px 0; }
.visits { list-style: none; padding: 0; margin: 0; }
.visits li { border-bottom: 1px solid var(--line); }
.visits a { display: grid; grid-template-columns: 84px 1fr auto; gap: 12px; align-items: center; padding: 8px 0; text-decoration: none; color: var(--text); }
.visits img, .visits .nopic { width: 84px; height: 84px; object-fit: cover; border-radius: 10px; background: var(--pic); display: block; }
.visits .when { text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
.unknown b { font-weight: 500; color: var(--dim); }
.tag { display: inline-block; font-size: 12px; border: 1px solid var(--line); border-radius: 10px; padding: 0 8px; margin: 2px 0 0 6px; color: var(--dim); }
.tag.open { color: var(--accent); border-color: var(--accent); }
.tag.wait { color: var(--warn); border-color: var(--warn); background: var(--warn-bg); }
.hero { width: 100%; max-height: 70vh; object-fit: contain; border-radius: 14px; background: #1b1f1c; display: block; }
.thumbs { display: flex; gap: 8px; overflow-x: auto; margin: 8px 0 12px; }
.thumbs figure { margin: 0; flex: none; text-align: center; font-size: 13px; }
.thumbs img { width: 84px; height: 84px; object-fit: cover; border-radius: 10px; background: var(--pic); flex: none; }
.pics { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; max-width: 420px; margin-bottom: 10px; }
.pics img { width: 100%; aspect-ratio: 1; object-fit: cover; border-radius: 10px; background: var(--pic); display: block; }
.notice { margin: 0 0 12px; }
.notice form { margin: 0; }
.kicker { font-size: 12px; font-weight: 700; color: var(--accent); text-transform: uppercase; letter-spacing: .03em; }
.bigq { font-size: 18px; font-weight: 700; }
.shots { display: flex; flex-wrap: wrap; gap: 10px; }
.shots figure { margin: 0; width: 260px; max-width: 100%; }
.shots img { width: 100%; aspect-ratio: 1; object-fit: cover; border-radius: 8px; display: block; background: var(--pic); }
.shots figcaption { font-size: 12px; color: var(--dim); }
.track { border-top: 1px solid var(--line); padding: 12px 0; }
.list { display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 12px; }
.list a { display: flex; gap: 12px; align-items: center; text-decoration: none; color: var(--text); }
.list img, .list .nopic { width: 72px; height: 72px; object-fit: cover; border-radius: 10px; background: var(--pic); flex: none; display: block; }
.sorts { display: flex; gap: 6px; flex-wrap: wrap; }
.sorts .btn.on { background: var(--soft); border-color: var(--accent); }
table { border-collapse: collapse; }
td, th { text-align: left; padding: 4px 14px 4px 0; border-bottom: 1px solid var(--line); vertical-align: top; }
#status, .status { font-size: 13px; color: var(--dim); font-variant-numeric: tabular-nums; }
select, input[type=password] { font: inherit; min-height: 44px; padding: 8px 12px; border-radius: 12px; border: 1px solid var(--line); background: var(--card); color: var(--text); min-width: 0; width: 100%; max-width: 420px; }
[hidden] { display: none !important; }
.settings { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; align-items: start; margin-top: 12px; }
.side { display: flex; flex-direction: column; gap: 16px; min-width: 0; }
.side > .card { margin: 0; min-width: 0; }
.settings .card p { margin: 10px 0; }
.card h2:first-child, .cardhead h2 { margin: 0 0 8px; }
.card h3 { font-size: 15px; margin: 0 0 8px; }
.cardhead h3 { margin: 0; }
.sub { border-top: 1px solid var(--line); margin-top: 14px; padding-top: 12px; }
.cardhead { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.sub > .cardhead { margin-bottom: 4px; }
.cam { border-top: 1px solid var(--line); padding: 10px 0; display: flex; flex-wrap: wrap; gap: 10px; justify-content: space-between; align-items: flex-start; }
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
.stack > label.switch { display: flex; gap: 10px; align-items: center; min-height: 44px; }
.switch input { width: 20px; height: 20px; }
.narrow { max-width: 480px; }
.still { width: 100%; max-width: 480px; border-radius: 10px; display: block; }
.problem { color: var(--warn); }
.goodtext { color: var(--accent); }
.tag.good { color: var(--accent); background: var(--soft); border-color: var(--accent); }
.chart { display: block; width: 100%; max-width: 560px; overflow: visible; }
.chart rect { fill: var(--accent); }
.chart line { stroke: var(--line); }
.chart text { fill: var(--dim); font-size: 11px; }
.chart rect.night, .ribbon rect.night { fill: var(--night); }
.chart line.sunline, .ribbon line.sunline { stroke: var(--sunline); stroke-dasharray: 3 3; }
.chorus { list-style: none; padding: 0; margin: 0; }
.chorus li { display: grid; grid-template-columns: 70px 1fr; column-gap: 10px; padding: 5px 0; border-bottom: 1px solid var(--line); }
.chorus time { white-space: nowrap; font-variant-numeric: tabular-nums; }
.chartnote { font-size: 12px; color: var(--dim); margin: 4px 0 0; }
.facts { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; margin: 0; }
.facts dt { font-size: 12px; color: var(--dim); }
.facts dd { margin: 0; font-weight: 600; }
.linkish { color: var(--accent); cursor: pointer; text-decoration: underline; }
@media (max-width: 719px) {
  .tabs { position: fixed; left: 0; right: 0; bottom: 0; z-index: 5; justify-content: space-around; border-top: 1px solid var(--line); border-bottom: 0; padding: 4px 8px 8px; }
  .tabs .brand { display: none; }
  .tabs { gap: 0; padding-left: 2px; padding-right: 2px; }
  .tabs a { padding: 10px 2px; font-size: 13px; white-space: nowrap; }
  .tabs .badge { min-width: 16px; padding: 0 4px; margin-left: 3px; font-size: 11px; }
  body { padding-bottom: 64px; }
  .visits a { grid-template-columns: 72px 1fr auto; }
  .visits img, .visits .nopic { width: 72px; height: 72px; }
}
`

const head = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="20">{{end}}
<title>{{.Title}}</title><style>` + css + `</style>{{template "deeplink"}}</head><body>
<nav class="tabs" aria-label="Sections"><span class="brand">LiferCam</span>
  <a href="{{at "/"}}"{{if eq .Active "today"}} class="on"{{end}}>Today</a>
  <a href="{{at "/live"}}"{{if eq .Active "live"}} class="on"{{end}}>Live</a>
  <a href="{{at "/check"}}"{{if eq .Active "check"}} class="on"{{end}}>Check{{if .CheckN}}<span class="badge">{{.CheckN}}</span>{{end}}</a>
  <a href="{{at "/list"}}"{{if eq .Active "list"}} class="on"{{end}}>Feeder list</a>
  <a href="{{at "/summary"}}"{{if eq .Active "summary"}} class="on"{{end}}>Summary</a>
  <a href="{{at "/settings"}}"{{if eq .Active "settings"}} class="on"{{end}}>Settings</a>
</nav>
<main>
{{with .Notice}}<div class="banner notice" role="status"><span>{{.Text}}</span>{{if .ID}}<form method="post" action="{{at (or .Action "/check/undo")}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{$.Next}}"><button>Undo</button></form>{{end}}</div>{{end}}`

const foot = `</main>
<footer><a href="{{at "/label"}}">Label sightings</a> &middot; <a href="{{at "/runs"}}">Bench runs</a> &middot; <a href="{{at "/loose"}}">Sightings that did not become visits</a></footer>
</body></html>`

// markForm is a one-button form that posts to /visit/mark for the visit on show.
var funcs = template.FuncMap{"plural": plural}

func mk(name, text string) *pageTmpl {
	t := template.New(name).Funcs(funcs).Funcs(atFunc(""))
	return &pageTmpl{base: template.Must(template.Must(template.Must(t.Parse(chartTmpl)).Parse(deepLinkTmpl)).Parse(text))}
}

const markForm = `<form method="post" action="{{at "/visit/mark"}}"><input type="hidden" name="run" value="{{.Run}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}">`

var dayTmpl = mk("day", noBoxTmpl+head+`
{{range .NoBoxes}}<section class="card">{{template "nobox" .}}</section>{{end}}
{{if .NoCamera}}<section class="card"><b>No camera yet</b><p><a href="{{at "/settings"}}">Open Settings</a> to say where the feeder is and add a camera.</p></section>{{end}}
<div class="dayhead">
  <div><h1>{{.Day}}</h1>
    <div class="dim">{{plural .Counted "visit" "visits"}} · {{plural .SpeciesN "species" "species"}} · {{.Unknown}} not named{{if .Waiting}} · {{.Waiting}} waiting for your yes{{end}}</div></div>
  <div class="daynav"><a class="btn" href="{{at .PrevLink}}" aria-label="Day before">&lsaquo;</a><a class="btn" href="{{at .NextLink}}" aria-label="Day after">&rsaquo;</a></div>
</div>
{{if .RunNote}}<p class="dim">{{.RunNote}}<a href="{{at "/"}}">Show the day across every live run</a></p>{{end}}
{{if .Live}}<section class="card"><b>Here now</b>
  <div>{{if .HereNames}}{{.HereNames}}{{else}}No bird at the feeder right now.{{end}}</div>
  {{range .HereLines}}<div class="status">{{.}}</div>{{end}}</section>{{end}}
{{if .CheckN}}<a class="banner" href="{{at "/check"}}"><span><b>{{.CheckN}} to check</b>
  {{if .CheckNew}}{{plural .CheckNew "species" "species"}} new to the feeder{{end}}{{if and .CheckNew .CheckDoubtful}}, {{end}}{{if .CheckDoubtful}}{{plural .CheckDoubtful "doubtful name" "doubtful names"}}{{end}}</span><span aria-hidden="true">&rsaquo;</span></a>{{end}}
{{with .Highlights}}<section class="card" aria-label="Highlights" style="margin-top:12px"><dl class="facts">
{{range .}}<div><dt>{{.Name}}</dt><dd>{{.Value}}</dd>{{if .Note}}<div class="dim">{{.Note}}</div>{{end}}</div>
{{end}}</dl></section>{{end}}
{{if .Species}}
<h2>Species today</h2>
<div class="species">
{{range .Species}}<a href="{{at .Link}}">{{if .Pic}}<img src="{{at .Pic}}" alt="{{.Name}}" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <b>{{.Name}}</b><span>{{.VisitsText}}</span>{{if .BackAfter}}<br><span class="tag good" style="margin-left:0">Back after {{.BackAfter}} days</span>{{end}}</a>
{{end}}</div>
{{end}}
{{with .Dawn}}<h2>Dawn chorus</h2>
<section class="card">{{if .Rows}}<ul class="chorus">{{range .Rows}}<li><time>{{.Time}}</time><span><a href="{{at .Link}}">{{.Name}}</a> <span class="dim">{{.How}} · {{.Sun}}</span></span></li>
{{end}}</ul>{{else}}<div>{{.Note}}</div>{{end}}
<div class="chartnote"><a href="{{at .SummaryLink}}">{{if .More}}{{.More}} more in the summary of this day{{else}}Summary of this day{{end}}</a></div></section>{{end}}
<h2>Visits by hour</h2>
{{if .Chart}}<section class="card">{{template "chart" .Chart}}</section>{{else}}<p class="dim">No visits yet.{{if .Visits}} Only visits that counted are shown here.{{end}}</p>{{end}}
{{template "daylist" .}}
{{if .HeardLink}}<h2>Heard</h2>
<ul class="heard">{{range .Heard}}<li><a href="{{at .Link}}">{{.Name}}</a> <span class="dim">{{.Times}} · last at {{.Last}}</span> · <a href="{{at .Listen}}">Listen</a></li>
{{end}}</ul>
<p><a href="{{at .HeardLink}}">The sounds of this day</a></p>{{end}}
<p class="dim"><a href="{{at .LooseLink}}">{{.Loose}} not counted</a></p>
<p><a href="{{at .FileLink}}">Save this day as a file</a></p>
{{if and .NotBirds (not .Sel.On)}}<details><summary>Not a bird ({{len .NotBirds}})</summary>
<ul class="visits">{{range .NotBirds}}<li class="unknown"><a href="{{at .Link}}">
  {{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Name}}</b><br><span class="dim">you said not a bird</span></span><span class="when">{{.Start}}</span></a></li>{{end}}</ul></details>{{end}}
`+foot+dayListTmpl)

var visitTmpl = mk("visit", head+`
<p><a href="{{at .Back}}">&lsaquo; Back to the day</a></p>
{{if .Clip}}<video id="clip" class="hero" controls preload="none" playsinline{{if .Big}} poster="{{at .Big}}"{{end}} src="{{at .Clip}}"></video>
<p id="clipfail" class="problem" role="alert" hidden>This browser cannot play the camera's video. Save the clip and open it in another player.</p>
<p><a class="btn" href="{{at .Clip}}" download>Save the clip</a></p>
<script>
(function(){
var v=document.getElementById("clip"),m=document.getElementById("clipfail");
function no(){m.hidden=false}
v.addEventListener("error",no);
v.addEventListener("loadedmetadata",function(){if(!v.videoWidth)no()});
})();
</script>{{end}}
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
{{if .Kept}}<button name="keep" value="no">Stop keeping</button>{{else}}<button name="keep" value="yes">Keep for good</button>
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
`+foot)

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
  <div class="btns" style="margin-top:10px">
    <form method="post" action="{{at "/check/yes"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="kind" value="{{.Kind}}"><input type="hidden" name="next" value="{{$.Next}}">
      <button class="primary">Yes, it comes here</button></form>
    <details class="more"><summary class="btn">No, it was&hellip;</summary>
      <form method="post" action="{{at "/check/no"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="kind" value="{{.Kind}}"><input type="hidden" name="next" value="{{$.Next}}">
        {{if $.NamesURL}}<div class="row"><input type="text" name="typed" list="names" placeholder="Type a bird name" autocomplete="off" aria-label="Type a bird name">
          <button name="to" value="typed">Use this name</button></div>{{end}}
        {{if .Guesses}}<div class="dim">or one of the next guesses</div>
        <div class="choices">{{range .Guesses}}<button name="to" value="{{.ID}}">{{.Name}}<span class="p">{{.P}}</span></button>{{end}}</div>{{end}}
        <div class="row"><button name="to" value="unknown">I do not know what it is</button></div>
        <label class="row"><input type="checkbox" name="never" value="1"> Never name {{.Name}} here</label>
        <div class="dim">This changes every visit of {{.Name}} you have not marked yourself, on any day.</div>
      </form>
    </details>
  </div>
</section>
{{else}}<p>Nothing is waiting for your check.</p>{{end}}
{{if and .Cards .NamesURL}}<datalist id="names"></datalist><script src="{{at .NamesURL}}" defer></script>{{end}}
`+foot)

var listTmpl = mk("list", head+listCSS+`
<h1>Feeder list</h1>
<p class="dim">{{plural .Total "species" "species"}} seen at this feeder.{{if .Waiting}} <a href="{{at "/check"}}">{{.Waiting}} waiting for your check.</a>{{end}}
 The list is built only from visits that counted.</p>
{{if .Total}}<p><a href="{{at "/list.csv"}}">Save this list as a file</a></p>{{end}}
<div class="row">
  <div class="sorts">{{range .SortLinks}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}">{{.Text}}</a>{{end}}</div>
  <form method="get" action="{{at "/list"}}" class="row" style="margin:0"><input type="hidden" name="sort" value="{{.Sort}}">
    <input type="search" id="find" name="q" value="{{.Q}}" autocomplete="off" placeholder="Find a species" aria-label="Find a species"><button>Find</button></form>
</div>
<div class="list">
{{range .Species}}<section class="card" data-find="{{.Find}}"{{if .Hidden}} hidden{{end}}><a href="{{at .Page}}">{{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Name}}</b>{{if .Regularity}}<span class="tag">{{.Regularity}}</span>{{end}}<br><span class="dim"><i>{{.Sci}}</i></span><br>{{.VisitsText}}{{with .Spark}}<svg class="spark" width="84" height="22" viewBox="0 0 84 22" role="img" aria-label="{{.Label}}"><title>{{.Label}}</title><polyline points="{{.Points}}"/><circle cx="{{.LastX}}" cy="{{.LastY}}" r="2"/></svg>{{end}}<span class="dim">First seen {{.First}}<br>Last seen {{.Last}}</span></span></a></section>
{{end}}
</div>
{{if .Total}}<p class="dim" id="nomatch"{{if .Shown}} hidden{{end}}>No species matches that.</p>{{else}}<p class="dim">No species has counted yet.</p>{{end}}
{{if .HeardOnly}}<h2>Heard but not seen</h2>
<p class="dim">Named from sound alone. These are not on the list of birds seen.</p>
<ul class="heard">{{range .HeardOnly}}<li data-find="{{.Find}}"{{if .Hidden}} hidden{{end}}><a href="{{at .Link}}">{{.Name}}</a> <span class="dim">{{.Times}} · first {{.First}} · last {{.Last}}</span></li>
{{end}}</ul>{{end}}
{{if .RuledOut}}<h2>Ruled out</h2>
<p class="dim">These are never named here. A visit of one shows as an unknown bird unless you marked it yourself.</p>
{{range .RuledOut}}<div class="card row" style="justify-content:space-between"><span><b>{{.Name}}</b> <span class="dim"><i>{{.Sci}}</i> · ruled out {{.When}}</span></span>
  <form method="post" action="{{at "/list/undo"}}" style="margin:0"><input type="hidden" name="species" value="{{.ID}}"><input type="hidden" name="next" value="{{$.Next}}"><button>Undo</button></form></div>
{{end}}{{end}}
`+listScript+foot)

var speciesTmpl = mk("species", aboutTmpl+head+`
<p><a href="{{at "/list"}}">&lsaquo; Feeder list</a></p>
<h1>{{.Name}}</h1>
<div class="dim">{{if .Sci}}<i>{{.Sci}}</i>{{end}}{{if .Regularity}}<span class="tag good">{{.Regularity}}</span>{{end}}</div>
{{with .Typical}}<p style="margin:6px 0 0">{{.}}</p>{{end}}
{{template "about" .About}}
{{if not .Visits}}<p>No visits yet.</p>{{with .Heard}}
<section class="card"><dl class="facts">
  <div><dt>Times heard</dt><dd>{{.Times}}</dd></div>
  <div><dt>First heard</dt><dd>{{.First}}</dd></div>
  <div><dt>Last heard</dt><dd>{{.Last}}</dd></div>
</dl></section>{{end}}{{else}}
<section class="card" style="margin-top:12px"><dl class="facts">
  <div><dt>First seen</dt><dd>{{.First}}</dd></div>
  <div><dt>Last seen</dt><dd>{{.Last}}</dd></div>
  <div><dt>Visits</dt><dd>{{.Visits}}</dd></div>
  <div><dt>Days seen</dt><dd>{{.Days}}</dd></div>
  {{with .Heard}}<div><dt>Times heard</dt><dd>{{.Times}}</dd></div>
  <div><dt>First heard</dt><dd>{{.First}}</dd></div>
  <div><dt>Last heard</dt><dd>{{.Last}}</dd></div>{{end}}
</dl>{{if .Share}}<p class="chartnote">{{.Share}}</p>{{end}}</section>
{{range .Charts}}<h2>{{.Heading}}</h2>
{{if .Chart}}<section class="card">{{template "chart" .Chart}}</section>{{else}}<p class="dim">{{.Empty}}</p>{{end}}
{{end}}
<h2>Newest visits</h2>
<ul class="visits">
{{range .Newest}}<li><a href="{{at .Link}}">
  {{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Date}}</b>{{if gt .Count 1}}<span class="tag">{{.Count}} at once</span>{{end}}{{if .Open}}<span class="tag open">here now</span>{{end}}{{range .Tags}}<span class="tag {{.Class}}">{{.Text}}</span>{{end}}<br><span class="dim">{{.Sure}}</span></span>
  <span class="when">{{.Start}}<br><span class="dim">{{.Length}}</span></span>
</a></li>
{{end}}</ul>
{{end}}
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
