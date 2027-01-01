package web

var micTmpl = mk("mic", head+`
<p><a href="{{at "/settings"}}">&lsaquo; Settings</a></p>
{{if .Off}}<p>This copy only shows earlier days, so there is nothing to set up here.</p>{{else}}
<div class="narrow">
<h1>{{.Title}}</h1>
<p class="dim">A microphone has no picture. LiferCam only listens to it for birds.</p>
<form method="post" action="{{at "/settings/mic/save"}}" class="stack"><input type="hidden" name="next" value="/settings">
  <input type="hidden" name="original" value="{{.F.Original}}">
  <label for="mic-name">Name</label>
  <input id="mic-name" type="text" name="name" value="{{.F.Name}}" maxlength="40" autocomplete="off">
  <label for="mic-kind">Kind</label>
  <select id="mic-kind" name="kind">
    <option value="network"{{if eq .F.Kind "network"}} selected{{end}}>Network address</option>
    <option value="usb"{{if eq .F.Kind "usb"}} selected{{end}}>USB microphone on this computer</option>
  </select>
  <div class="stack" data-kind="network">
    <label for="mic-address">Address of the sound stream (for a network address)</label>
    <input id="mic-address" type="text" name="address" value="{{.F.Address}}" placeholder="rtsp://" autocomplete="off" autocapitalize="none" spellcheck="false">
    {{if .F.KeepAddress}}<div class="dim">The address holds a password, so it is not shown. Leave empty to keep it.</div>{{end}}
    <label for="mic-user">User name (if it asks for one)</label>
    <input id="mic-user" type="text" name="user" value="{{.F.User}}" autocomplete="off" autocapitalize="none" spellcheck="false">
    <label for="mic-pass">Password</label>
    <input id="mic-pass" type="password" name="password" autocomplete="new-password"{{if .F.HasPassword}} placeholder="Leave empty to keep the current password"{{end}}>
    {{if .F.HasPassword}}<div class="dim">Leave empty to keep the current password.</div>{{end}}
    <div class="dim">The password is kept on this box only and is never shown again.</div>
  </div>
  <div class="stack" data-kind="usb">
    {{if .F.Devices}}<label for="mic-device">USB microphone</label>
    <select id="mic-device" name="device">{{range .F.Devices}}<option value="{{.Device}}"{{if eq .Device $.F.Device}} selected{{end}}>{{.Name}} ({{.Device}})</option>{{end}}</select>
    {{else}}<div class="dim">No USB microphone or other recording device was found on this computer; in Docker the sound device has to be given to the container (see docs/docker.md).</div>{{end}}
  </div>
  <label class="switch"><input type="checkbox" name="listen" value="on"{{if .F.Listen}} checked{{end}}> Listen to this microphone</label>
  <button class="primary">{{.Button}}</button>
</form>
{{if .Question}}<details class="more"><summary class="btn">Remove this microphone</summary>
  <form method="post" action="{{at "/settings/mic/remove"}}"><input type="hidden" name="next" value="/settings"><input type="hidden" name="name" value="{{.F.Original}}">
    <p>{{.Question}}</p><button>Yes, remove it</button></form></details>{{end}}
</div>
<script>
(function(){
var kind=document.getElementById("mic-kind");
function show(){document.querySelectorAll("[data-kind]").forEach(function(e){e.hidden=e.getAttribute("data-kind")!==kind.value})}
kind.addEventListener("change",show);show();
})();
</script>{{end}}
`+foot)
