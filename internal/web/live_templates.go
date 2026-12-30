package web

var liveTmpl = mk("live", head+`
<style>
.live video, .live img.liveimg { width: 100%; max-height: 75vh; aspect-ratio: 16 / 9; object-fit: contain; border-radius: 10px; background: #000; display: block; }
.live h2 { margin-top: 0; }
.live label { display: inline-flex; gap: 8px; align-items: center; min-height: 44px; }
.live .btns { align-items: center; margin-top: 8px; }
.live .live-state { font: 11px/1.3 ui-monospace, monospace; color: var(--dim); overflow-wrap: anywhere; }
</style>
<h1>Live</h1>
{{if not .Watching}}<p class="dim">This copy of LiferCam is not watching any camera.</p>
{{else if not .Cameras}}<section class="card"><b>No camera yet</b><p><a href="{{at "/settings"}}">Open Settings</a> to add a camera.</p></section>
{{else}}{{range .Cameras}}<section class="card live" data-camera="{{.Name}}" data-base="{{at .Base}}">
  <div class="cardhead"><h2>{{.Name}}</h2><span class="dim live-health">{{.State}}</span></div>
  <video muted playsinline autoplay></video>
  <img class="liveimg" alt="The newest picture from {{.Name}}" hidden>
  <p class="problem live-why" role="status" hidden></p>
  <p class="dim live-behind" hidden></p>
  <div class="btns">
    <button type="button" class="primary live-sound">Sound on</button>
    {{if .HasSharp}}<label><input type="checkbox" class="live-sharp"> Sharp</label>{{end}}
  </div>
  <p class="live-state" hidden></p>
</section>
{{end}}<script src="{{at "/live/player.js"}}"></script>
{{end}}
<noscript><p>The live view needs JavaScript.</p></noscript>
`+foot)
