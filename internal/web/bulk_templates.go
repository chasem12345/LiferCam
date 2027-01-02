package web

// The day page's filters, Select mode and the question before deleting.

const bulkCSS = `
.listhead { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.filters { display: flex; flex-wrap: wrap; gap: 8px; margin: 0 0 8px; }
.filters select { width: auto; max-width: 100%; }
.visits label { display: grid; grid-template-columns: 28px 84px 1fr auto; gap: 12px; align-items: center; padding: 8px 0; cursor: pointer; }
.visits input[type=checkbox] { width: 28px; height: 28px; margin: 0; accent-color: var(--accent); }
.visits li:has(input:checked) { background: var(--soft); }
.bar { position: fixed; left: 0; right: 0; bottom: 0; z-index: 4; background: var(--card); border-top: 1px solid var(--line); padding: 8px 12px; max-height: 70vh; overflow-y: auto; }
.bar > div { max-width: 1100px; margin: 0 auto; }
.bar .top { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
.bar .btn, .bar button { padding: 8px 12px; }
.bar .choices { margin: 8px 0; }
.bar details.pop[open] { flex-basis: 100%; order: 1; }
.danger { color: #b3261e; border-color: #b3261e; }
.offscreen { position: absolute; left: -9999px; }
@media (prefers-color-scheme: dark) { .danger { color: #ff9e95; border-color: #ff9e95; } }
@media (max-width: 719px) {
  /* Behind the page's own bottom navigation, with room to clear it even
     where its names wrap onto two lines. */
  .bar { padding-bottom: 84px; }
  .visits label { grid-template-columns: 28px 64px 1fr auto; gap: 10px; }
  .visits label img, .visits label .nopic { width: 64px; height: 64px; }
}
`

// dayListTmpl is the list of visits on the day page: the filters, the list as
// links, or in Select mode as ticks in a form with the actions under it.
const dayListTmpl = `{{define "daylist"}}
<style>` + bulkCSS + `</style>
<div class="listhead"><h2>{{if .Sel.On}}Visits, newest first{{else}}Seen and heard, newest first{{end}}</h2>
{{if .Sel.On}}<a class="btn" href="{{at .Sel.Done}}">Done</a>{{else if .Sel.Total}}<a class="btn" href="{{at .Sel.Link}}">Select</a>{{end}}</div>
{{if or .Sel.Species .Sel.Cameras .Sel.Areas}}<form method="get" action="{{at "/"}}" class="filters" id="filters">
{{range .Sel.Keep}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">{{end}}
{{if .Sel.Species}}<select name="species" aria-label="Species">{{range .Sel.Species}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>{{end}}
{{if .Sel.Cameras}}<select name="camera" aria-label="Camera">{{range .Sel.Cameras}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>{{end}}
{{if .Sel.Areas}}<select name="area" aria-label="Area">{{range .Sel.Areas}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>{{end}}
<button>Show</button></form>{{end}}
{{if .Sel.Filtered}}<p class="dim">Showing {{.Sel.Shown}} of {{plural .Sel.Total "visit" "visits"}}. <a href="{{at .Sel.ClearAll}}">Show all</a></p>{{end}}
{{if .Sel.On}}{{template "picking" .}}{{else}}
<nav class="sorts feedchips" aria-label="Show">{{range .FeedChips}}<a class="btn{{if .Current}} on{{end}}" href="{{at .Link}}"{{if .Current}} aria-current="true"{{end}}>{{.Text}}</a>{{end}}</nav>
{{if .Feed}}<ul class="visits feed">
{{range .Feed}}{{with .Visit}}<li class="{{if .Unknown}}unknown{{end}}"><a href="{{at .Link}}">
  {{template "card" .}}
</a></li>
{{else}}{{template "heardcard" .Heard}}
{{end}}{{end}}</ul>{{else}}<p class="dim">{{.FeedEmpty}}</p>{{end}}
{{end}}
<script>
(function(){
var f=document.getElementById("filters");
if(f){f.addEventListener("change",function(){f.submit()});f.querySelector("button").hidden=true}
})();
</script>
{{end}}
{{define "card"}}{{if .Pic}}<img src="{{at .Pic}}" alt="" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <span><b>{{.Name}}</b>{{if gt .Count 1}}<span class="tag">{{.Count}} at once</span>{{end}}{{if .Open}}<span class="tag open">here now</span>{{end}}{{range .Tags}}<span class="tag {{.Class}}">{{.Text}}</span>{{end}}
    <br><span class="dim">{{if .Sure}}{{.Sure}} · {{end}}{{if .Sub}}{{.Sub}} · {{end}}{{plural .Tracks "sighting" "sightings"}}{{if .ShowCamera}} · {{.Camera}}{{end}}{{if .Area}} · {{.Area}}{{end}}</span></span>
  <span class="when">{{.Start}}<br><span class="dim">{{.Length}}</span></span>{{end}}
{{define "picking"}}
<form method="post" action="{{at "/visits/bulk"}}" id="pick">
<input type="hidden" name="next" value="{{.Sel.Done}}">
<button name="to" value="typed" class="offscreen" tabindex="-1" aria-hidden="true">Use this name</button>
{{if .Visits}}<ul class="visits">
{{range .Visits}}<li class="{{if .Unknown}}unknown{{end}}"><label><input type="checkbox" name="v" value="{{.Pick}}"{{if $.Sel.All}} checked{{end}}>
  {{template "card" .}}
</label></li>
{{end}}</ul>{{else}}<p class="dim">No visit to tick here.</p>{{end}}
{{if .NotBirds}}<details{{if not .Visits}} open{{end}}><summary>Not a bird ({{len .NotBirds}})</summary>
<ul class="visits">{{range .NotBirds}}<li class="unknown"><label><input type="checkbox" name="v" value="{{.Pick}}">
  {{template "card" .}}
</label></li>{{end}}</ul></details>{{end}}
<div class="bar"><div>
  <div class="top"><b id="ticked" role="status">{{if .Sel.All}}All shown ticked{{else}}Tick visits{{end}}</b>
    <span class="btns"><a class="btn" id="all" href="{{at .Sel.AllLink}}">Select all shown</a><a class="btn" href="{{at .Sel.Done}}">Done</a></span></div>
  <div class="btns">
    <button name="do" value="right" class="primary">Right</button>
    <button name="do" value="notbird">Not a bird</button>
    <details class="pop"><summary class="btn">It was&hellip;</summary>
      {{if .NamesURL}}<div class="row"><input type="text" name="typed" list="names" placeholder="Type a bird name" autocomplete="off" aria-label="Type a bird name">
        <button name="to" value="typed">Use this name</button></div>{{end}}
      {{if .Sel.Guesses}}<div class="dim">or one of the birds of this day</div>
      <div class="choices">{{range .Sel.Guesses}}<button name="to" value="{{.ID}}">{{.Name}}</button>{{end}}</div>{{end}}
      <div class="row"><button name="to" value="unknown">I do not know what they are</button></div>
    </details>
    <details class="pop"><summary class="btn">More</summary>
      <div class="btns" style="margin-top:8px">
        <button name="do" value="clear">Clear my marks</button>
        <button name="do" value="keep">Keep for good</button>
        <button name="do" value="unkeep">Stop keeping</button>
        <button name="do" value="delete" class="danger">Delete</button>
      </div>
    </details>
  </div>
</div></div>
</form>
{{if .NamesURL}}<datalist id="names"></datalist><script src="{{at .NamesURL}}" defer></script>{{end}}
<script>
(function(){
var form=document.getElementById("pick"),say=document.getElementById("ticked"),bar=form.querySelector(".bar");
var boxes=function(){return form.querySelectorAll("input[name=v]")};
function count(){var n=form.querySelectorAll("input[name=v]:checked").length;
say.textContent=n===0?"Tick visits":n===1?"1 ticked":n+" ticked"}
form.addEventListener("change",count);count();
document.getElementById("all").addEventListener("click",function(e){e.preventDefault();
boxes().forEach(function(b){if(!b.closest("details:not([open])"))b.checked=true});count()});
var pops=form.querySelectorAll("details.pop");
var nav=document.querySelector("nav.tabs");
function room(){var under=nav&&getComputedStyle(nav).position==="fixed";
bar.style.paddingBottom=under?(nav.offsetHeight+8)+"px":"";
document.body.style.paddingBottom=(bar.offsetHeight+16)+"px"}
addEventListener("resize",room);
pops.forEach(function(d){d.addEventListener("toggle",function(){
if(d.open)pops.forEach(function(o){if(o!==d)o.open=false});room()})});
room();
})();
</script>
{{end}}`

var deleteTmpl = mk("delete", head+`
<h1>Delete</h1>
<p>{{.Question}}</p>
<form method="post" action="{{at "/visits/bulk"}}"><input type="hidden" name="do" value="delete"><input type="hidden" name="confirm" value="yes"><input type="hidden" name="next" value="{{.Back}}">
{{range .Picks}}<input type="hidden" name="v" value="{{.}}">{{end}}
<div class="btns"><button class="danger">{{.Yes}}</button><a class="btn" href="{{at .Back}}">No, keep them</a></div></form>
<style>`+bulkCSS+`</style>
`+foot)
