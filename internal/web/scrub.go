package web

// The "Scrub / still" player: a full-screen view of one clip with frame steps,
// slow speeds, pinch zoom and pictures saved from it. One small script of its
// own, served once and kept by the browser (as names.js is). Every button
// with the class "scrub-open" opens it; without the script the buttons stay
// hidden and the pages' own players and links work as before.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"
)

var scrubVersion = func() string {
	sum := sha256.Sum256([]byte(scrubScript))
	return hex.EncodeToString(sum[:8])
}()

// scrubTag loads the player on a page that has clips.
var scrubTag = `<script src="{{at "/scrub.js?v=` + scrubVersion + `"}}" defer></script>`

func (s *Server) scrubJS(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", `"`+scrubVersion+`"`)
	if r.URL.Query().Get("v") == scrubVersion {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache") // an old or bare address: ask again
	}
	http.ServeContent(w, r, "scrub.js", time.Time{}, bytes.NewReader([]byte(scrubScript)))
}

// The browser behaviour the script relies on:
//
//	Pointer Events   https://developer.mozilla.org/en-US/docs/Web/API/Pointer_events
//	                 https://developer.mozilla.org/en-US/docs/Web/API/Pointer_events/Pinch_zoom_gestures
//	                 https://developer.mozilla.org/en-US/docs/Web/API/Element/setPointerCapture
//	touch-action     https://developer.mozilla.org/en-US/docs/Web/CSS/touch-action
//	videoWidth       https://developer.mozilla.org/en-US/docs/Web/API/HTMLVideoElement/videoWidth
//	                 (0 until the metadata is read)
//	drawImage        https://developer.mozilla.org/en-US/docs/Web/API/CanvasRenderingContext2D/drawImage
//	                 (the source rectangle is in the video's own pixels)
//	pushState        https://developer.mozilla.org/en-US/docs/Web/API/History/pushState
//	popstate         https://developer.mozilla.org/en-US/docs/Web/API/Window/popstate_event
//	fetch progress   https://developer.mozilla.org/en-US/docs/Web/API/Fetch_API/Using_Fetch
//	                 https://developer.mozilla.org/en-US/docs/Web/API/ReadableStreamDefaultReader/read
//
// A clip's frames are stamped with the time each arrived from the camera, so
// they are not evenly apart: a step of 1/25 s would skip some and stay on
// others. The script asks for the times of the frames (mp4times.go) and steps
// from one to the next.
const scrubScript = `(function(){
"use strict";
var MAX=8,SLOW="Could not download the clip first. Seeking may be slower.";

// ---- the zoom, as plain sums ----
// A zoom z is {s, x, y}: the video, which fills the stage, is drawn with
// translate(x,y) scale(s) from its top left corner.
function clamp(v,a,b){return v<a?a:v>b?b:v}
// box says where the picture lies in a W by H stage (object-fit: contain).
function box(W,H,vw,vh){
if(!(vw>0&&vh>0))return {W:W,H:H,ox:0,oy:0,pw:W,ph:H};
var k=Math.min(W/vw,H/vh),pw=vw*k,ph=vh*k;
return {W:W,H:H,ox:(W-pw)/2,oy:(H-ph)/2,pw:pw,ph:ph};
}
// A picture wider than the stage covers it; a narrower one stays in the middle.
function axis(t,s,S,o,p){
if(s*p<=S)return S/2-s*(o+p/2);
return clamp(t,S-s*(o+p),-s*o);
}
function limit(b,z){
var s=clamp(z.s,1,MAX);
if(s===1)return {s:1,x:0,y:0};
return {s:s,x:axis(z.x,s,b.W,b.ox,b.pw)+0,y:axis(z.y,s,b.H,b.oy,b.ph)+0};
}
// pinch: what was under m0, between the fingers at the start, goes to m, and
// the zoom follows how far apart they are (d0 at the start, d now).
function pinch(b,z,m0,d0,m,d){
var s=clamp(z.s*d/(d0||1),1,MAX);
return limit(b,{s:s,x:m.x-s*(m0.x-z.x)/z.s,y:m.y-s*(m0.y-z.y)/z.s});
}
function zoomAt(b,z,p,s){s=clamp(s,1,MAX);return pinch(b,z,p,1,p,s/z.s)}
function doubleTap(b,z,p){return z.s>1?{s:1,x:0,y:0}:zoomAt(b,z,p,3)}
// crop is the part of the picture on screen, in the video's own pixels.
function crop(b,z,vw,vh){
function side(t,S,o,p,n){
var a=Math.max(o,-t/z.s),e=Math.min(o+p,(S-t)/z.s);
var from=clamp(Math.round((a-o)*n/p),0,n-1),to=clamp(Math.round((e-o)*n/p),from+1,n);
return [from,to-from];
}
var h=side(z.x,b.W,b.ox,b.pw,vw),v=side(z.y,b.H,b.oy,b.ph,vh);
return {x:h[0],y:v[0],w:h[1],h:v[1]};
}

// ---- frames ----
// A frame under 5 ms after the one before is part of a burst: the browser
// cannot be made to show it, so it is no step of its own.
function frameTimes(all){
var last=-1;
return all.filter(function(t){if(t-last<0.005)return false;last=t;return true});
}
// stepTarget is the time to seek to for n frames on from t.
function stepTarget(times,t,n){
if(!times.length)return t+n/25;
// The frame on screen is the last that starts at or before t.
var a=0,b=times.length-1;
while(a<b){var c=(a+b+1)>>1;if(times[c]<=t+0.0001)a=c;else b=c-1}
var i=clamp(a+n,0,times.length-1);
// Near the frame's end: asked for its first milliseconds, Edge often shows
// the frame before.
return i+1<times.length?times[i+1]-0.0005:times[i]+0.001;
}

// ---- the download ----
// load fetches the whole clip; progress is told the bytes so far and in all
// (0 when the server does not say).
function load(url,signal,progress){
return fetch(url,{signal:signal}).then(function(r){
if(!r.ok)throw new Error("HTTP "+r.status);
var total=Number(r.headers.get("content-length"))||0;
if(!r.body||!r.body.getReader)return r.blob();
var reader=r.body.getReader(),parts=[],got=0;
function next(){
return reader.read().then(function(x){
if(x.done){
if(total&&got<total)throw new Error("cut short");
return new Blob(parts,{type:"video/mp4"});
}
parts.push(x.value);got+=x.value.length;progress(got,total);
return next();
});
}
return next();
});
}
function progressText(got,total){
if(total)return "Loading the clip, "+Math.min(100,Math.floor(got*100/total))+"%";
return "Loading the clip, "+(got/1e6).toFixed(0)+" MB";
}

// ---- the player ----
var css=".scrub-open{min-height:52px;font-weight:600}"+
".sc{position:fixed;left:0;top:0;right:0;bottom:0;z-index:100;display:flex;flex-direction:column;background:#0b0d0c;color:#fff}"+
".sc-top{display:flex;align-items:center;justify-content:space-between;gap:10px;padding:6px 8px}"+
".sc-title{font-weight:600;overflow:hidden;white-space:nowrap;text-overflow:ellipsis;min-width:0}"+
".sc-stage{position:relative;flex:1 1 0;min-width:0;min-height:0;overflow:hidden;touch-action:none;user-select:none;-webkit-user-select:none;-webkit-touch-callout:none}"+
".sc-stage video{display:block;width:100%;height:100%;object-fit:contain;transform-origin:0 0}"+
".sc-reset{position:absolute;right:8px;top:8px}"+
".sc-msg{position:absolute;left:12px;right:12px;top:50%;transform:translateY(-50%);margin:0;text-align:center;text-shadow:0 1px 3px #000}"+
".sc-msg a{display:inline-block;margin-top:10px}"+
".sc-note{position:absolute;left:8px;right:8px;bottom:4px;margin:0;font-size:13px;text-align:center;text-shadow:0 1px 3px #000;pointer-events:none}"+
".sc-panel{flex:none;background:var(--card);color:var(--text);padding:8px 8px calc(8px + env(safe-area-inset-bottom,0px));display:flex;flex-direction:column;gap:8px;width:100%;max-width:720px;margin:0 auto;border-radius:14px 14px 0 0}"+
".sc-panel button{min-height:52px;min-width:0;padding:4px;font-weight:600;line-height:1.2;touch-action:manipulation}"+
".sc-panel button:disabled{opacity:.45;cursor:default}"+
".sc-seek{display:flex;align-items:center;gap:10px}"+
".sc-seek input{flex:1;min-width:0;height:44px;margin:0;accent-color:var(--accent)}"+
".sc-time{font-variant-numeric:tabular-nums;white-space:nowrap;font-size:13px}"+
".sc-steps{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:6px}"+
".sc-speeds{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:6px}"+
".sc-speeds button{min-height:44px}"+
".sc-speeds button[aria-pressed=true]{background:var(--soft);border-color:var(--accent)}"+
".sc-saves{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:6px}"+
".sc-saves .sc-off{visibility:hidden}"+
"@media (orientation:landscape) and (max-height:560px){.sc{flex-direction:row;flex-wrap:wrap;align-content:stretch}"+
".sc-top{position:absolute;left:0;top:0;z-index:2;max-width:calc(100% - 360px)}"+
".sc-stage{height:100%}.sc-panel .sc-steps button{font-size:13px;padding:2px}.sc-panel{width:360px;height:100%;overflow-y:auto;border-radius:0;margin:0;justify-content:safe center}}";

var ui=null,styled=false;
// own says whether the current history entry is the open player's. Each
// opening has a number of its own: a page reloaded with the player open keeps
// an entry with an old one.
function own(){return !!history.state&&history.state.lifercamScrub===ui.id}

function make(tag,cls,text,parent){
var e=document.createElement(tag);
if(cls)e.className=cls;
if(text)e.textContent=text;
if(parent)parent.appendChild(e);
return e;
}
function button(text,parent,f,cls){
var b=make("button",cls||"",text,parent);
b.type="button";
b.addEventListener("click",f);
return b;
}

function open(from){
if(ui)return;
if(!styled){make("style","",css,document.head);styled=true}
var u=ui={id:Date.now()+Math.random(),from:from,url:from.getAttribute("data-clip"),name:from.getAttribute("data-name"),
z:{s:1,x:0,y:0},box:box(1,1,0,0),times:[],blob:null,direct:false,ready:false,failed:false,
abort:window.AbortController?new AbortController():null,pointers:new Map(),drag:false,want:null,inerted:[]};
Array.prototype.forEach.call(document.querySelectorAll("video"),function(v){v.pause()});

var root=u.root=make("div","sc");
root.setAttribute("role","dialog");
root.setAttribute("aria-modal","true");
root.setAttribute("aria-label","Scrub and still");
var top=make("div","sc-top","",root);
make("span","sc-title",from.getAttribute("data-title")||"",top);
button("Close",top,close);

var stage=u.stage=make("div","sc-stage","",root);
var v=u.v=make("video","","",stage);
v.playsInline=true;v.setAttribute("playsinline","");v.preload="auto";
u.reset=button("Reset zoom",stage,unzoom,"sc-reset");
// Also on the lift: after a quick pan the browser may send no click.
u.reset.addEventListener("pointerup",unzoom);
u.reset.hidden=true;
u.msg=make("p","sc-msg","Loading the clip",stage);
u.msg.setAttribute("role","status");
u.note=make("p","sc-note","",stage);
u.note.setAttribute("role","status");

var panel=make("div","sc-panel","",root);
var seek=make("div","sc-seek","",panel);
var bar=u.bar=make("input","","",seek);
bar.type="range";bar.min=0;bar.max=0;bar.step="any";bar.value=0;
bar.setAttribute("aria-label","Place in the clip");
u.time=make("span","sc-time","",seek);
var steps=make("div","sc-steps","",panel);
u.controls=[bar];
u.controls.push(button("Back 1 s",steps,function(){sec(-1)}));
u.controls.push(button("Back 1 frame",steps,function(){frame(-1)}));
u.play=button("Play",steps,toggle,"primary");
u.controls.push(u.play);
u.controls.push(button("Forward 1 frame",steps,function(){frame(1)}));
u.controls.push(button("Forward 1 s",steps,function(){sec(1)}));
var speeds=make("div","sc-speeds","",panel);
speeds.setAttribute("role","group");
speeds.setAttribute("aria-label","Speed");
u.speeds=[["1x",1],["1/2x",0.5],["1/4x",0.25]].map(function(s){
var b=button(s[0],speeds,function(){speed(s[1])});
b.rate=s[1];u.controls.push(b);return b;
});
var saves=make("div","sc-saves","",panel);
u.controls.push(button("Save this picture",saves,function(){save(false)}));
u.zoomSave=button("Save the zoomed part",saves,function(){save(true)},"sc-off");
u.controls.push(u.zoomSave);
u.controls.forEach(function(c){c.disabled=true});
speed(1);

// The page behind cannot be reached while the player is open.
Array.prototype.forEach.call(document.body.children,function(c){
if(!c.inert){c.inert=true;u.inerted.push(c)}
});
u.overflow=document.body.style.overflow;
document.body.style.overflow="hidden";
document.body.appendChild(root);
// An entry of its own, so that the phone's back button closes the player.
history.pushState({lifercamScrub:u.id},"");

listen(u);
resize();
frames(u);
download(u);
u.play.focus();
}

function frames(u){
var at=u.from.getAttribute("data-frames");
if(!at)return;
fetch(at).then(function(r){return r.json()}).then(function(all){u.times=frameTimes(all)}).catch(function(){});
}

function download(u){
load(u.url,u.abort?u.abort.signal:undefined,function(got,total){
if(ui===u)u.msg.textContent=progressText(got,total);
}).then(function(b){
if(ui!==u)return;
u.blob=URL.createObjectURL(b);
u.v.src=u.blob;
u.msg.textContent="Opening the clip";
},function(){
if(ui!==u)return;
u.direct=true;
u.note.textContent=SLOW;
u.msg.textContent="Opening the clip";
u.v.src=u.url;
});
}

function cannot(u){
if(ui!==u||u.failed)return;
u.failed=true;
u.note.textContent="";
u.msg.hidden=false;
u.msg.textContent=u.direct?"This clip could not be loaded or played here.":"This device cannot play the camera's video (HEVC).";
make("br","","",u.msg);
var a=make("a","btn","Download the clip",u.msg);
a.href=u.url;a.setAttribute("download","");
u.controls.forEach(function(c){c.disabled=true});
}

function listen(u){
var v=u.v,stage=u.stage,bar=u.bar;
v.addEventListener("error",function(){cannot(u)});
v.addEventListener("loadedmetadata",function(){
if(!v.videoWidth){cannot(u);return}
bar.max=v.duration;
resize();sync();
});
v.addEventListener("loadeddata",function(){
if(u.ready||u.failed||!v.videoWidth)return;
u.ready=true;
u.msg.hidden=true;
u.controls.forEach(function(c){c.disabled=false});
u.play.focus();
var go=v.play();if(go&&go.catch)go.catch(function(){});
});
v.addEventListener("play",function(){u.play.textContent="Pause";tick(u)});
v.addEventListener("pause",function(){u.play.textContent="Play";sync()});
v.addEventListener("timeupdate",sync);
v.addEventListener("seeked",function(){
if(u.want!==null){var t=u.want;u.want=null;v.currentTime=t}
sync();
});
// While a finger drags the scrubber, one seek at a time.
bar.addEventListener("input",function(){
u.drag=true;
var t=Number(bar.value);
if(v.seeking)u.want=t;else v.currentTime=t;
showTime(t);
});
bar.addEventListener("change",function(){u.drag=false;go(Number(bar.value))});

stage.addEventListener("pointerdown",down);
stage.addEventListener("pointermove",move);
stage.addEventListener("pointerup",up);
stage.addEventListener("pointercancel",up);
stage.addEventListener("lostpointercapture",up);
stage.addEventListener("wheel",wheel,{passive:false});
if(window.ResizeObserver){u.observer=new ResizeObserver(resize);u.observer.observe(stage)}
}

function sync(){
var u=ui;if(!u||u.drag)return;
u.bar.value=u.v.currentTime;
showTime(u.v.currentTime);
}
function showTime(t){
ui.time.textContent=t.toFixed(2)+" s / "+(ui.v.duration||0).toFixed(2)+" s";
}
function tick(u){
if(ui!==u||u.v.paused||!window.requestAnimationFrame)return;
sync();
window.requestAnimationFrame(function(){tick(u)});
}
function go(t){
var v=ui.v;
ui.want=null;
if(v.duration&&t>v.duration)t=v.duration;
v.currentTime=t<0?0:t;
sync();
}
function toggle(){
if(!ui.ready||ui.failed)return;
var v=ui.v;
if(v.paused){var p=v.play();if(p&&p.catch)p.catch(function(){})}else v.pause();
}
function sec(n){if(ui.ready&&!ui.failed)go(ui.v.currentTime+n)}
function frame(n){
if(!ui.ready||ui.failed)return;
ui.v.pause();
go(stepTarget(ui.times,ui.v.currentTime,n));
}
function speed(r){
ui.v.defaultPlaybackRate=r;ui.v.playbackRate=r;
ui.speeds.forEach(function(b){b.setAttribute("aria-pressed",b.rate===r?"true":"false")});
}

// ---- zoom and pan ----
function setZoom(z){
var u=ui;
u.z=z;
u.v.style.transform=z.s>1?"translate("+z.x+"px,"+z.y+"px) scale("+z.s+")":"";
u.reset.hidden=!(z.s>1);
u.zoomSave.className=z.s>1?"":"sc-off";
}
function unzoom(){if(ui)setZoom({s:1,x:0,y:0})}
// resize keeps what was in the middle of the stage there.
function resize(){
var u=ui;if(!u)return;
var r=u.stage.getBoundingClientRect(),was=u.box,z=u.z;
var b=u.box=box(r.width,r.height,u.v.videoWidth,u.v.videoHeight);
if(!(z.s>1))return;
var cx=((was.W/2-z.x)/z.s-was.ox)/was.pw,cy=((was.H/2-z.y)/z.s-was.oy)/was.ph;
setZoom(limit(b,{s:z.s,x:b.W/2-z.s*(b.ox+cx*b.pw),y:b.H/2-z.s*(b.oy+cy*b.ph)}));
}
function point(e){
var r=ui.stage.getBoundingClientRect();
return {x:e.clientX-r.left,y:e.clientY-r.top};
}
function two(){
var a=Array.from(ui.pointers.values());
return {m:{x:(a[0].x+a[1].x)/2,y:(a[0].y+a[1].y)/2},d:Math.hypot(a[0].x-a[1].x,a[0].y-a[1].y)};
}
// gesture notes where a pan or a pinch starts from, each time a finger is put
// down or lifted.
function gesture(){
var u=ui;
if(u.pointers.size>=2){var t=two();u.start={z:u.z,m:t.m,d:t.d}}
else if(u.pointers.size===1)u.start={z:u.z,m:u.pointers.values().next().value};
}
function down(e){
var u=ui;
if(!u||e.target===u.reset||e.target.tagName==="A"||(e.pointerType==="mouse"&&e.button!==0))return;
e.preventDefault();
if(u.stage.setPointerCapture){try{u.stage.setPointerCapture(e.pointerId)}catch(err){}}
var p=point(e);
u.pointers.set(e.pointerId,p);
u.tap=u.pointers.size===1?{p:p,at:e.timeStamp}:null;
gesture();
}
function move(e){
var u=ui;
if(!u||!u.pointers.has(e.pointerId))return;
var p=point(e);
u.pointers.set(e.pointerId,p);
if(u.tap&&Math.hypot(p.x-u.tap.p.x,p.y-u.tap.p.y)>10)u.tap=null;
var s=u.start;
if(u.pointers.size>=2){var t=two();setZoom(pinch(u.box,s.z,s.m,s.d,t.m,t.d))}
else if(u.z.s>1)setZoom(limit(u.box,{s:s.z.s,x:s.z.x+p.x-s.m.x,y:s.z.y+p.y-s.m.y}));
}
function up(e){
var u=ui;
if(!u||!u.pointers.has(e.pointerId))return;
u.pointers.delete(e.pointerId);
gesture();
var tap=u.tap;
if(e.type!=="pointerup"){u.tap=u.last=null;return}
if(!tap||u.pointers.size||e.timeStamp-tap.at>300)return;
u.tap=null;
var last=u.last;
if(last&&tap.at-last.at<350&&Math.hypot(tap.p.x-last.p.x,tap.p.y-last.p.y)<30){
u.last=null;
setZoom(doubleTap(u.box,u.z,tap.p));
}else u.last=tap;
}
function wheel(e){
var u=ui;if(!u)return;
e.preventDefault();
var dy=e.deltaY*(e.deltaMode===1?16:e.deltaMode===2?400:1);
setZoom(zoomAt(u.box,u.z,point(e),u.z.s*Math.exp(-dy*0.002)));
}

// ---- saving ----
function save(zoomed){
var u=ui;if(!u||!u.ready||u.failed)return;
var v=u.v;
if(v.seeking){v.addEventListener("seeked",function(){if(ui===u)save(zoomed)},{once:true});return}
if(!v.videoWidth)return;
var r=zoomed?crop(u.box,u.z,v.videoWidth,v.videoHeight):{x:0,y:0,w:v.videoWidth,h:v.videoHeight};
var c=document.createElement("canvas");
c.width=r.w;c.height=r.h;
c.getContext("2d").drawImage(v,r.x,r.y,r.w,r.h,0,0,r.w,r.h);
var name=u.name+"-"+v.currentTime.toFixed(2)+"s"+(zoomed?"-zoomed":"")+".png";
// A 4K PNG takes a few seconds on a phone.
u.note.textContent="Making the picture";
c.toBlob(function(b){
if(!b){u.note.textContent="The picture could not be made.";return}
if(ui!==u)return;
u.note.textContent=u.direct?SLOW:"";
var a=document.createElement("a");
a.href=URL.createObjectURL(b);a.download=name;
// Inside the player: the page behind is inert.
u.root.appendChild(a);a.click();u.root.removeChild(a);
setTimeout(function(){URL.revokeObjectURL(a.href)},60000);
},"image/png");
}

// ---- closing ----
function close(){
if(!ui)return;
// Going back takes the player's own entry off; popstate then closes it.
if(own())history.back();
else shut();
}
function shut(){
var u=ui;if(!u)return;
ui=null;
if(u.abort)u.abort.abort();
if(u.observer)u.observer.disconnect();
u.v.pause();
u.v.removeAttribute("src");
u.v.load();
if(u.blob)URL.revokeObjectURL(u.blob);
document.body.removeChild(u.root);
u.inerted.forEach(function(c){c.inert=false});
document.body.style.overflow=u.overflow;
if(u.from.focus)u.from.focus();
}

window.addEventListener("popstate",function(){
if(ui&&!own())shut();
});
window.addEventListener("resize",resize);
function keys(e){
if(!ui||e.altKey||e.ctrlKey||e.metaKey)return;
var f={Escape:close," ":toggle,ArrowLeft:function(){sec(-1)},ArrowRight:function(){sec(1)},
",":function(){frame(-1)},".":function(){frame(1)}}[e.key];
if(!f)return;
// Space on a button would press it too.
e.preventDefault();e.stopPropagation();
if(e.type==="keydown")f();
}
document.addEventListener("keydown",keys,true);
document.addEventListener("keyup",function(e){if(e.key===" ")keys(e)},true);

Array.prototype.forEach.call(document.querySelectorAll(".scrub-open"),function(b){
b.addEventListener("click",function(){open(b)});
b.hidden=false;
});

window.lifercamScrub={box:box,limit:limit,pinch:pinch,zoomAt:zoomAt,doubleTap:doubleTap,crop:crop,
frameTimes:frameTimes,stepTarget:stepTarget,load:load,progressText:progressText};
})();
`
