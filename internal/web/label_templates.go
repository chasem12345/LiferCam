package web

const labelIDs = `<input type="hidden" name="run" value="{{.Run}}"><input type="hidden" name="id" value="{{.ID}}">`

var labelTmpl = mk("label", head+`
<style>
.label { max-width: 560px; margin: 0 auto; }
.label .hero { max-height: 45vh; }
.label .two { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin: 8px 0; }
.label .two img { width: 100%; height: 20vh; object-fit: contain; border-radius: 10px; background: #1b1f1c; display: block; }
.answers { display: flex; flex-direction: column; gap: 10px; }
.answers form { margin: 0; }
.answers button, .answers summary { width: 100%; min-height: 56px; font-size: 17px; }
.answers .p { color: var(--dim); margin-left: 8px; }
.answers details[open] > summary { margin-bottom: 8px; }
</style>
<div class="label">
<h1>Label</h1>
<p class="dim">{{.Tally.Today}} labelled today, {{.Tally.Total}} in total{{if .Tally.Total}}: {{.Counts}}{{end}}.</p>
{{if .Found}}
<a href="{{at .Big}}"><img class="hero" src="{{at .Big}}" alt="The bird to name"></a>
{{if .Pics}}<div class="two">{{range .Pics}}<a href="{{at .}}"><img src="{{at .}}" alt="Another picture of it"></a>{{end}}</div>{{end}}
<p><b class="bigq">{{.Name}}</b>{{if .Sub}} <span class="dim">{{.Sub}}</span>{{end}}<br>
<span class="dim">{{.When}} · {{.Camera}}{{if gt .Count 1}} · up to {{.Count}} at once{{end}}</span></p>
<div class="answers">
{{if .Right}}<form method="post" action="{{at "/label/mark"}}">`+labelIDs+`<button class="primary" name="verdict" value="right" data-key="1">Right: {{.Right}}</button></form>{{end}}
{{if .Guesses}}<form method="post" action="{{at "/label/mark"}}" class="answers">`+labelIDs+`<input type="hidden" name="verdict" value="renamed">
{{range .Guesses}}<button name="to" value="{{.ID}}" data-key="{{.Key}}">{{.Name}}<span class="p">{{.P}}</span></button>{{end}}</form>{{end}}
{{if .NamesURL}}<details><summary class="btn" data-key="4">Another bird&hellip;</summary>
<form method="post" action="{{at "/label/mark"}}" class="answers">`+labelIDs+`<input type="hidden" name="verdict" value="renamed">
<input type="text" name="typed" list="names" placeholder="Type a bird name" autocomplete="off" aria-label="Type a bird name" required style="max-width:none">
<button name="to" value="typed">Use this name</button></form></details>{{end}}
<form method="post" action="{{at "/label/mark"}}">`+labelIDs+`<button name="verdict" value="notbird" data-key="5">Not a bird</button></form>
<form method="post" action="{{at "/label/mark"}}">`+labelIDs+`<button name="verdict" value="unclear" data-key="c">Can't tell</button></form>
<form method="post" action="{{at "/label/skip"}}">`+labelIDs+`<button data-key="s">Skip</button></form>
</div>
<p class="dim">On a computer: 1 to 5 for the buttons from Right to Not a bird, n not a bird, c can't tell, s skip, u undo.</p>
{{else}}<p>No sighting is left to label.</p>
{{if .Tally.Skipped}}<form method="post" action="{{at "/label/unskip"}}"><button>Show the {{.Tally.Skipped}} skipped again</button></form>{{end}}{{end}}
{{if .Tally.CanUndo}}<form method="post" action="{{at "/label/undo"}}"><p><button data-key="u">Undo the last one</button></p></form>{{end}}
</div>
{{if .NamesURL}}<datalist id="names"></datalist><script src="{{at .NamesURL}}" defer></script>{{end}}
<script>
(function(){
var sent=false;
document.addEventListener("keydown",function(e){
if(e.ctrlKey||e.metaKey||e.altKey||e.repeat||sent||/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName))return;
var k=e.key.toLowerCase();if(k==="n")k="5";
var b=/^[1-5csu]$/.test(k)&&document.querySelector('[data-key="'+k+'"]');
if(!b)return;
e.preventDefault();
if(b.tagName!=="SUMMARY")sent=true;
b.click();
if(b.tagName==="SUMMARY"){var i=b.parentNode.querySelector("input[name=typed]");if(i)i.focus()}
});
})();
</script>
`+foot)
