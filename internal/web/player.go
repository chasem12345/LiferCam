package web

// The clip player of the visit page: buttons that seek and step, and one that
// saves the picture on screen.
//
// A clip's frames are stamped with the time each arrived from the camera, so
// they are not evenly apart: a step of 1/25 s would skip some and stay on
// others. The page asks for the times of the frames (mp4times.go) and steps
// from one to the next.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func clipFramesLink(run, id string) string {
	return "/visit/frames?" + url.Values{"run": {run}, "id": {id}}.Encode()
}

// stillName is the start of the name a picture saved from a visit's clip gets;
// the page adds how far into the clip it was.
func (s *Server) stillName(species string, notBird bool, start time.Time) string {
	name := "unnamed"
	switch {
	case notBird:
		name = "not-a-bird"
	case species != "":
		if w := fileWord(s.name(species)); w != "" {
			name = strings.ToLower(w)
		}
	}
	return name + "-" + start.In(s.loc()).Format("20060102-150405")
}

// clipFrames answers with the times of a visit's clip's frames in seconds, an
// empty list when they cannot be told (the page then steps by 1/25 s).
func (s *Server) clipFrames(w http.ResponseWriter, r *http.Request) {
	row, _, ok, err := s.Store.Visit(r.URL.Query().Get("run"), r.URL.Query().Get("id"))
	if err != nil {
		fail(w, err)
		return
	}
	if !ok || row.ClipFile == "" {
		http.NotFound(w, r)
		return
	}
	times := []float64{}
	if f, err := s.openClip(row.ClipFile); err == nil {
		defer f.Close()
		if st, err := f.Stat(); err == nil {
			for _, t := range mp4FrameTimes(f, st.Size()) {
				// Five places are a hundredth of a millisecond.
				n, _ := strconv.ParseFloat(strconv.FormatFloat(t, 'f', 5, 64), 64)
				times = append(times, n)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(times) //nolint:errcheck // the browser has gone
}

// openClip opens a visit's clip wherever it is.
func (s *Server) openClip(rel string) (*os.File, error) {
	where, ok, err := s.Store.ClipPlace(rel)
	if err != nil {
		return nil, err
	}
	if ok && where != "" {
		return s.Store.OpenAwayClip(where, rel)
	}
	root, err := os.OpenRoot(s.Store.MediaDir())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(rel))
}

const playerCSS = `
.seek { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; margin: 8px 0; max-width: 560px; }
.seek button { min-height: 56px; padding: 6px; font-weight: 600; line-height: 1.2; }
.seek .save { grid-column: 1 / -1; }
`

// clipTmpl is the clip on the visit page. The video's own controls work without
// the script; the buttons show only with it.
const clipTmpl = `{{define "clip"}}<style>` + playerCSS + `</style>
<video id="clip" class="hero" controls preload="none" playsinline{{if .Big}} poster="{{at .Big}}"{{end}} src="{{at .Clip}}" data-frames="{{at .Frames}}" data-name="{{.Still}}"></video>
<p id="clipfail" class="problem" role="alert" hidden>This browser cannot play the camera's video. Save the clip and open it in another player.</p>
<div class="seek" id="seek" hidden>
<button type="button" data-sec="-1">Back 1 s</button>
<button type="button" data-frame="-1">Back 1 frame</button>
<button type="button" data-frame="1">Forward 1 frame</button>
<button type="button" data-sec="1">Forward 1 s</button>
<button type="button" class="save" id="still">Save this picture</button>
</div>
<p><a class="btn" href="{{at .Clip}}" download>Save the clip</a></p>
<script>
(function(){
var v=document.getElementById("clip"),m=document.getElementById("clipfail"),bar=document.getElementById("seek");
var times=[],last=-1,asked=false,waiting=null;
function no(){m.hidden=false}
v.addEventListener("error",no);
v.addEventListener("loadedmetadata",function(){if(!v.videoWidth)no()});
// The clip is not fetched until it is wanted.
function ready(f){
if(v.readyState>=2){f();return}
if(!waiting){
v.addEventListener("loadeddata",function(){var g=waiting;waiting=null;if(g)g()},{once:true});
v.preload="auto";
if(v.networkState!==2)v.load();
}
waiting=f;
}
// A frame under 5 ms after the one before is part of a burst: the browser
// cannot be made to show it, so it is no step of its own.
function frames(f){
if(asked||!window.fetch){f();return}
fetch(v.getAttribute("data-frames")).then(function(r){return r.json()}).then(function(all){
times=all.filter(function(t){if(t-last<0.005)return false;last=t;return true});
asked=true;f()},f);
}
function go(t){
if(v.duration&&t>v.duration)t=v.duration;
v.currentTime=t<0?0:t;
}
// frameAt is the frame on screen: the last that starts at or before t.
function frameAt(t){
var a=0,b=times.length-1;
while(a<b){var c=(a+b+1)>>1;if(times[c]<=t+0.0001)a=c;else b=c-1}
return a;
}
function step(n){
v.pause();
if(!times.length){go(v.currentTime+n/25);return}
var i=Math.max(0,Math.min(times.length-1,frameAt(v.currentTime)+n));
// Near the frame's end: asked for its first milliseconds, Edge often shows
// the frame before.
go(i+1<times.length?times[i+1]-0.0005:times[i]+0.001);
}
function sec(n){ready(function(){go(v.currentTime+n)})}
function frame(n){ready(function(){frames(function(){step(n)})})}
function save(){
ready(function(){
if(v.seeking){v.addEventListener("seeked",save,{once:true});return}
if(!v.videoWidth)return;
var c=document.createElement("canvas");
c.width=v.videoWidth;c.height=v.videoHeight;
c.getContext("2d").drawImage(v,0,0,c.width,c.height);
var name=v.getAttribute("data-name")+"-"+v.currentTime.toFixed(2)+"s.png";
c.toBlob(function(b){
if(!b)return;
var a=document.createElement("a");
a.href=URL.createObjectURL(b);a.download=name;
document.body.appendChild(a);a.click();document.body.removeChild(a);
setTimeout(function(){URL.revokeObjectURL(a.href)},60000);
},"image/png");
});
}
Array.prototype.forEach.call(bar.querySelectorAll("button[data-sec]"),function(b){
b.addEventListener("click",function(){sec(Number(b.getAttribute("data-sec")))})});
Array.prototype.forEach.call(bar.querySelectorAll("button[data-frame]"),function(b){
b.addEventListener("click",function(){frame(Number(b.getAttribute("data-frame")))})});
document.getElementById("still").addEventListener("click",save);
// Caught before the video's own controls, which would seek a second time.
document.addEventListener("keydown",function(e){
if(e.altKey||e.ctrlKey||e.metaKey||/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName))return;
var f={ArrowLeft:function(){sec(-1)},ArrowRight:function(){sec(1)},",":function(){frame(-1)},".":function(){frame(1)}}[e.key];
if(!f)return;
e.preventDefault();e.stopPropagation();f();
},true);
bar.hidden=false;
})();
</script>{{end}}`
