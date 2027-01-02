package web

// The Kept page. Play puts the clip where the picture is; without the script it
// is a link to the visit's page, which has the player. "Scrub / still"
// (scrub.go) opens the full-screen one.

const keptCSS = `
.shelf { display: grid; grid-template-columns: repeat(2, minmax(0, 360px)); gap: 12px; }
.shelf .card { margin: 0; padding: 8px; display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.shelf a.visit { display: block; text-decoration: none; color: var(--text); }
.shelf img, .shelf .nopic, .shelf video { width: 100%; aspect-ratio: 4 / 3; object-fit: cover; border-radius: 10px; background: var(--pic); display: block; }
.shelf video { object-fit: contain; background: #1b1f1c; }
.shelf b { display: block; margin-top: 6px; }
.shelf .play { margin-top: auto; }
`

var keptTmpl = mk("kept", head+`
<style>`+keptCSS+`</style>
<p><a href="{{at "/list"}}">&lsaquo; Feeder list</a></p>
<h1>Kept</h1>
<p class="dim">These visits never have their pictures or clip cleared.</p>
<h2>First and newest of each species</h2>
{{range .Shelf}}{{template "keptrow" .}}{{else}}<p class="dim">No species has counted yet.</p>{{end}}
<h2>Kept for good</h2>
{{range .Kept}}{{template "keptrow" .}}{{else}}<p class="dim">Nothing yet. Use Keep for good on a visit's page.</p>{{end}}
<script>
(function(){
var links=document.querySelectorAll("a.play");
Array.prototype.forEach.call(links,function(a){
a.addEventListener("click",function(e){
e.preventDefault();
var card=a.parentNode,pic=card.querySelector("img,.nopic"),v=document.createElement("video");
v.controls=true;v.playsInline=true;v.src=a.getAttribute("data-clip");
v.addEventListener("error",function(){
var p=document.createElement("p");p.className="problem";
p.textContent="This browser cannot play the camera's video. Open the visit to save the clip.";
card.replaceChild(p,v);
});
pic.parentNode.removeChild(pic);
card.insertBefore(v,card.firstChild);
a.parentNode.removeChild(a);
var go=v.play();if(go&&go.catch)go.catch(function(){});
});
});
})();
</script>
`+scrubTag+foot+`{{define "keptrow"}}<h3>{{if .Page}}<a href="{{at .Page}}">{{.Name}}</a>{{else}}{{.Name}}{{end}}</h3>
<div class="shelf">{{range .Cards}}<section class="card"><a class="visit" href="{{at .Link}}">{{if .Pic}}<img src="{{at .Pic}}" alt="{{.Name}}" loading="lazy">{{else}}<span class="nopic"></span>{{end}}
  <b>{{if .Label}}{{.Label}}{{else}}{{.Name}}{{end}}</b><span class="dim">{{.When}}</span></a>
{{if .Clip}}<a class="btn play" href="{{at .Link}}" data-clip="{{at .Clip}}" aria-label="Play the clip of {{.Name}}, {{.When}}">&#9654; Play</a>
<button type="button" class="scrub-open" data-clip="{{at .Clip}}" data-frames="{{at .Frames}}" data-name="{{.Still}}" data-title="{{.Name}}" hidden>Scrub / still</button>{{end}}</section>
{{end}}</div>{{end}}`)
