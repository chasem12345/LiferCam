package web

// The pieces of the pages that play sounds (sound.go).

// soundBlocks are the parts shared by the page of a day's sounds and a
// species' page: "sound" is one run, "never" the button that rules a species
// out, and "players" the style and the Raw sound switch.
const soundBlocks = `
{{define "sound"}}<div class="snd">
  <div><b>{{.When}}</b> <span class="dim">{{.Sure}}</span></div>
  {{if .Picture}}<img src="{{at .Picture}}" alt="Picture of the sound: {{.Name}}, {{.When}}" width="640" height="160" loading="lazy">
  <audio controls preload="none" src="{{at .Clean}}"></audio>
  <div class="row"><label class="raw"><input type="checkbox" data-clean="{{at .Clean}}" data-raw="{{at .Raw}}"> Raw sound</label> <a href="{{at .Save}}">Save</a>{{else}}<div class="dim">No recording is kept for this one.</div>
  <div class="row">{{end}}
    <form method="post" action="{{at "/heard/notbird"}}"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}"><button>Not this bird</button></form></div>
</div>{{end}}
{{define "never"}}<form method="post" action="{{at "/heard/never"}}"><input type="hidden" name="species" value="{{.Species}}"><input type="hidden" name="next" value="{{.Next}}">
<button>Never name this here</button>
<div class="dim">{{.Name}} is then left out, heard and seen, also on visits you have not marked yourself.</div></form>{{end}}
{{define "players"}}<style>
.snd { border-top: 1px solid var(--line); padding: 10px 0; max-width: 640px; }
.snd img { display: block; width: 100%; height: auto; border-radius: 8px; margin: 4px 0; }
.snd audio { display: block; width: 100%; }
.snd .row { gap: 16px; }
.snd .row form { margin: 0 0 0 auto; }
.raw { display: inline-flex; gap: 8px; align-items: center; min-height: 44px; }
.hsum { cursor: pointer; min-height: 44px; padding: 10px 0; }
.hsum::before { content: "+"; display: inline-block; width: 20px; color: var(--accent); font-weight: 700; }
details[open] > .hsum::before { content: "\2212"; }
</style>
<script>
document.querySelectorAll(".raw input").forEach(function(box){
  function set(){
    var a=box.closest(".snd").querySelector("audio"), going=!a.paused;
    a.src=box.checked?box.dataset.raw:box.dataset.clean;
    if(going)a.play();
  }
  box.addEventListener("change",set);
  if(box.checked)set();
});
</script>{{end}}
`

var heardTmpl = mk("heard", head+`
<p><a href="{{at .Back}}">&lsaquo; Back to the day</a></p>
<div class="dayhead">
  <div><h1>Heard</h1><div class="dim">{{.Day}}</div></div>
  <div class="daynav"><a class="btn" href="{{at .PrevLink}}" aria-label="Day before">&lsaquo;</a><a class="btn" href="{{at .NextLink}}" aria-label="Day after">&rsaquo;</a></div>
</div>
{{range .Species}}<details class="card" id="s-{{.ID}}" style="margin-top:12px"{{if .Open}} open{{end}}>
  <summary class="hsum"><b>{{.Name}}</b> <span class="dim">{{.Times}} · last at {{.Last}}</span></summary>
  <p><a href="{{at .Link}}">About this species</a></p>
  {{range .Runs}}{{template "sound" .}}{{end}}
  {{template "never" .Never}}
</details>
{{else}}<p class="dim">Nothing was heard on this day.</p>{{end}}
{{if .Taken}}<h2>Taken out by you</h2>
<ul class="heard">{{range .Taken}}<li class="row" style="justify-content:space-between"><span>{{.Name}} <span class="dim">at {{.When}}</span></span>
  <form method="post" action="{{at "/heard/putback"}}" style="margin:0"><input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="next" value="{{.Next}}"><button>Put back</button></form></li>
{{end}}</ul>{{end}}
{{template "players"}}
`+foot+soundBlocks)
