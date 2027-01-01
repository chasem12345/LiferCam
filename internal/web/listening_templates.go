package web

// The Sound page (listening.go). The sound that is played and the sound that is
// drawn are one: both go through one AnalyserNode in the browser. Its colours
// are matplotlib's "magma" (by Nathaniel J. Smith and Stefan van der Walt,
// released as CC0), here nine points of it with straight lines between.

var soundTmpl = mk("sound", head+`
<p><a href="{{at "/settings"}}">&lsaquo; Settings</a></p>
<h1>Listen and tune</h1>
{{if .Off}}<p>This copy is not listening to any camera or microphone, so there is nothing to hear here.</p>{{else}}
<form method="get" action="{{at "/sound"}}" class="row">
  <label for="source">Source</label>
  <select id="source" name="source">{{range .Sources}}<option value="{{.Name}}"{{if eq .Name $.Chosen.Name}} selected{{end}}>{{.Name}} ({{if .Mic}}microphone{{else}}camera{{end}}): {{.State}}</option>{{end}}</select>
  <noscript><button>Choose</button></noscript>
</form>
<p class="dim" id="state">{{.Chosen.Name}}: {{.Chosen.State}}{{if .Chosen.Why}}, {{.Chosen.Why}}{{end}}.</p>
<div id="desk" data-source="{{.Chosen.Name}}" data-live="{{at "/sound/live"}}" data-state="{{at "/sound/state"}}">
<section class="card">
  <div class="row">
    <button type="button" class="primary" id="start">Start</button>
    <label class="pick"><input type="radio" name="view" value="raw" checked> As it arrives</label>
    <label class="pick"><input type="radio" name="view" value="filtered"> As the model hears it</label>
  </div>
  <p class="dim" id="note" role="status">Press Start to hear it and see it.</p>
  <canvas id="spec" width="900" height="360" role="img" aria-label="Spectrogram, 0 to 16 kHz, the last 20 seconds"></canvas>
  <div class="row"><span>Level</span> <meter id="meter" min="-90" max="0" value="-90"></meter> <span id="level" class="dim">-</span></div>
  <div>Background level, as it arrives: <b id="bgraw">-</b> · as the model hears it: <b id="bgfiltered">-</b></div>
  <div class="dim">The quietest tenth of the seconds of the last minute, in dB below full scale.</div>
  <ul class="heard" id="heard"></ul>
</section>
<section class="card">
  <h2>Filter for {{.Chosen.Name}}</h2>
  {{if .Saved}}<p class="goodtext">Saved. The model uses it from the next few seconds on.</p>{{end}}
  <form id="filter" method="post" action="{{at "/sound/save"}}" class="stack">
    <input type="hidden" name="source" value="{{.Chosen.Name}}"><input type="hidden" name="next" value="/settings">
    <label for="highpass">Cut what is lower than (road noise, wind, hum)</label>
    <select id="highpass" name="highpass">{{range .Highpass}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <label for="lowpass">Cut what is higher than (hiss, whine)</label>
    <select id="lowpass" name="lowpass">{{range .Lowpass}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <label for="denoise">Take away steady noise</label>
    <select id="denoise" name="denoise">{{range .Denoise}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="btns"><button type="button" id="try">Try</button><button class="primary">Save for this source</button></div>
    <div class="dim" id="saved" role="status">Try changes only what you hear and see here.</div>
    <div class="dim">Filters like these were measured to lose birds on a test feeder, so they are off unless you choose them; the list of birds heard over the next days is the real test.</div>
    <div class="dim">Taking away steady noise, at any strength, also made the model name birds that were not in the unfiltered sound. It is best kept for listening with Try.</div>
  </form>
</section>
</div>
<style>
#spec { display: block; width: 100%; height: auto; border-radius: 8px; background: #000004; }
.pick { display: inline-flex; gap: 6px; align-items: center; min-height: 44px; }
#meter { width: 200px; height: 16px; }
</style>
<script>
(function(){
var desk=document.getElementById("desk"), src=desk.dataset.source;
var $=function(id){return document.getElementById(id)};
$("source").addEventListener("change",function(){this.form.submit()});
var canvas=$("spec"); canvas.width=Math.max(300,canvas.clientWidth); // one canvas pixel a screen pixel, so the words stay readable
var g=canvas.getContext("2d"), left=48, W=canvas.width-left, H=canvas.height, span=20;
var pic=document.createElement("canvas"); pic.width=W; pic.height=H;
var p=pic.getContext("2d"); p.fillStyle="rgb(0,0,4)"; p.fillRect(0,0,W,H);
var magma=[[0,0,4],[28,16,68],[79,18,123],[129,37,129],[181,54,122],[229,80,100],[251,135,97],[254,194,135],[252,253,191]];
var colours=[];
for(var i=0;i<256;i++){var x=i/255*8, k=Math.min(7,Math.floor(x)), t=x-k;
  colours.push([0,1,2].map(function(c){return Math.round(magma[k][c]+(magma[k+1][c]-magma[k][c])*t)}))}
var audio=null, analyser, gains, bins, times, stop=null, timer=null, poll=null;
var next=0, px=0, last=0, offset=0, opened=0, heard=[], stats, tried=null;
var column=p.createImageData(1,H);

function view(){return document.querySelector("input[name=view]:checked").value}
function setView(){if(!gains)return; gains[0].gain.value=view()==="raw"?1:0; gains[1].gain.value=view()==="raw"?0:1}
document.querySelectorAll("input[name=view]").forEach(function(r){r.addEventListener("change",setView)});
function choice(){return "highpass="+$("highpass").value+"&lowpass="+$("lowpass").value+"&denoise="+$("denoise").value}
function fresh(){stats=[{sum:0,n:0,seconds:[]},{sum:0,n:0,seconds:[]}]}

function axis(){
  g.clearRect(0,0,left,H);
  g.fillStyle=getComputedStyle(document.body).color; g.font="12px system-ui, sans-serif"; g.textBaseline="middle"; g.textAlign="right";
  [1,2,4,8,12,16].forEach(function(f){var y=H-f/16*H; g.fillText(f+" kHz",left-4,Math.max(7,y))});
}
function labels(){
  if(!audio)return;
  var edge=Date.now()+offset-Math.max(0,next-audio.currentTime)*1000;
  g.font="13px system-ui, sans-serif"; g.textBaseline="top"; g.textAlign="left";
  var row=0;
  heard.forEach(function(b){
    var x=left+W-(edge-b.start)/1000/span*W, end=left+W-(edge-b.end)/1000/span*W;
    if(end<left)return;
    x=Math.max(left,x); var y=4+(row++%4)*18, wide=g.measureText(b.name).width+8;
    x=Math.min(x,left+W-wide);
    g.fillStyle="rgba(0,0,0,0.7)"; g.fillRect(x,y,wide,17);
    g.fillStyle="#fff"; g.fillText(b.name,x+4,y+2);
  });
}
function draw(){
  var now=performance.now(); px+=(now-last)/1000*W/span; last=now;
  var dx=Math.min(W,Math.floor(px)); px-=Math.floor(px);
  if(dx>0){
    analyser.getByteFrequencyData(bins);
    var perBin=audio.sampleRate/analyser.fftSize;
    for(var y=0;y<H;y++){
      var at=Math.round((1-(y+0.5)/H)*16000/perBin), c=colours[at<bins.length?bins[at]:0];
      column.data[4*y]=c[0]; column.data[4*y+1]=c[1]; column.data[4*y+2]=c[2]; column.data[4*y+3]=255;
    }
    p.drawImage(pic,-dx,0);
    for(var i=0;i<dx;i++)p.putImageData(column,W-dx+i,0);
  }
  g.drawImage(pic,left,0); axis(); labels();
  analyser.getFloatTimeDomainData(times);
  var sum=0; for(var j=0;j<times.length;j++)sum+=times[j]*times[j];
  var db=10*Math.log10(Math.max(sum/times.length,1e-9));
  $("meter").value=db; $("level").textContent=db.toFixed(0)+" dB";
}
// The level of the quietest tenth of the seconds, as the noise measurement of
// the program does it.
function background(c,v){
  var s=stats[c]; s.sum+=v*v; s.n++;
  if(s.n<32000)return;
  var power=s.sum/s.n; s.sum=0; s.n=0;
  if(power>1e-10)s.seconds.push(power);
  if(s.seconds.length>60)s.seconds.shift();
  if(!s.seconds.length)return;
  var sorted=s.seconds.slice().sort(function(a,b){return a-b});
  var cut=sorted[Math.max(Math.floor(sorted.length*0.1),1)-1];
  $(c?"bgfiltered":"bgraw").textContent=(10*Math.log10(cut)).toFixed(1)+" dB";
}
function play(bytes){
  var n=bytes.length>>2, v=new DataView(bytes.buffer,bytes.byteOffset,n*4);
  var both=[new Float32Array(n),new Float32Array(n)];
  for(var i=0;i<n;i++)for(var c=0;c<2;c++){var s=v.getInt16(4*i+2*c,true)/32768; both[c][i]=s; background(c,s)}
  var now=audio.currentTime;
  if(next<now+0.02)next=now+0.3;
  if(next>now+1.5)return; // too far behind: let it go, to stay live
  for(var c2=0;c2<2;c2++){
    var b=audio.createBuffer(1,n,32000); b.copyToChannel(both[c2],0);
    var node=audio.createBufferSource(); node.buffer=b; node.connect(gains[c2]); node.start(next);
  }
  next+=n/32000;
}
function listen(tries){
  if(stop)stop.abort();
  var mine=stop=new AbortController();
  var url=desk.dataset.live+"?source="+encodeURIComponent(src)+"&view=both&"+(tried===null?choice():tried);
  fetch(url,{signal:mine.signal,cache:"no-store"}).then(function(r){
    if(r.status===429&&tries>0){setTimeout(function(){if(stop===mine)listen(tries-1)},700);return}
    if(!r.ok||!r.body)return r.text().then(function(t){$("note").textContent=t||"The sound could not be opened."});
    var reader=r.body.getReader(), rest=new Uint8Array(0), got=false;
    function more(){return reader.read().then(function(x){
      if(x.done){if(stop===mine)$("note").textContent="The sound ended. Press Stop, then Start.";return}
      var all=new Uint8Array(rest.length+x.value.length); all.set(rest); all.set(x.value,rest.length);
      var whole=all.length-all.length%4;
      if(whole){ if(!got){got=true;$("note").textContent="Listening."} play(all.subarray(0,whole)) }
      rest=all.slice(whole);
      return more();
    })}
    return more();
  }).catch(function(){if(stop===mine&&!mine.signal.aborted)$("note").textContent="The sound stopped. Press Stop, then Start."});
}
function ask(){
  fetch(desk.dataset.state+"?source="+encodeURIComponent(src),{cache:"no-store"}).then(function(r){return r.json()}).then(function(s){
    offset=s.now-Date.now(); if(!opened)opened=s.now;
    $("state").textContent=src+": "+s.state+(s.why?", "+s.why:"")+".";
    heard=s.heard.filter(function(b){return b.end>=opened-span*1000});
    var list=$("heard"); list.textContent="";
    heard.slice().reverse().forEach(function(b){var li=document.createElement("li");
      li.textContent=b.name+", "+b.sure+" sure, at "+new Date(b.start).toLocaleTimeString(); list.appendChild(li)});
  }).catch(function(){});
}
function start(){
  var Ctx=window.AudioContext||window.webkitAudioContext;
  try{audio=new Ctx({sampleRate:32000})}catch(e){audio=new Ctx()}
  analyser=audio.createAnalyser(); analyser.fftSize=2048; analyser.smoothingTimeConstant=0;
  analyser.minDecibels=-105; analyser.maxDecibels=-35;
  analyser.connect(audio.destination);
  gains=[audio.createGain(),audio.createGain()]; gains.forEach(function(x){x.connect(analyser)}); setView();
  bins=new Uint8Array(analyser.frequencyBinCount); times=new Float32Array(analyser.fftSize);
  audio.resume(); next=0; px=0; last=performance.now(); fresh();
  $("start").textContent="Stop"; $("note").textContent="Waiting for sound...";
  listen(3); timer=setInterval(draw,40);
}
function halt(){
  if(stop)stop.abort(); stop=null; clearInterval(timer); audio.close(); audio=null; gains=null;
  $("start").textContent="Start"; $("note").textContent="Stopped.";
}
$("start").addEventListener("click",function(){audio?halt():start()});
$("try").addEventListener("click",function(){
  tried=choice(); $("saved").textContent="Trying this here. It is not saved.";
  var other=document.querySelector("input[value=filtered]"); other.checked=true; setView();
  if(audio){fresh(); listen(3)}else start();
});
$("filter").addEventListener("submit",function(e){
  e.preventDefault();
  var form=this;
  fetch(form.action,{method:"POST",body:new URLSearchParams(new FormData(form))}).then(function(r){
    if(!r.ok)throw new Error();
    tried=null; $("saved").textContent="Saved. The model uses it from the next few seconds on.";
    if(audio){fresh(); listen(3)}
  }).catch(function(){$("saved").textContent="It could not be saved."});
});
axis(); g.drawImage(pic,left,0); fresh(); ask(); poll=setInterval(ask,2000);
})();
</script>{{end}}
`+foot)
