package web

// The Settings page is two columns on a wide screen: the left one for what
// LiferCam connects to (cameras, microphones, Home Assistant, this box), the
// right one for the birds and what is kept. Each column is its own stack, so a
// tall card never leaves a hole beside a short one. On a narrow screen the two
// stacks melt into one and the "order" on each card sets the reading order.
var settingsTmpl = mk("settings", noBoxTmpl+whereTmpl+head+`
<h1>Settings</h1>
{{if .Off}}<p>This copy only shows earlier days, so there is nothing to set up here.</p>{{else}}
{{if .Done}}<div class="banner" role="status"><span>{{.Done}}</span></div>{{end}}
<div class="settings">
<div class="side">
<section class="card" style="order:1">
  <div class="cardhead"><h2>Cameras</h2><a class="btn primary" href="{{at "/settings/camera"}}">Add a camera</a></div>
  {{if .Only}}<p class="dim">This copy was started to watch only {{.Only}}.</p>{{end}}
  {{range .Cameras}}<div class="cam">
    <div class="camtext">
      <div><b>{{.Name}}</b> <span class="tag {{.Class}}">{{.Badge}}</span></div>
      {{if .Failure}}<div class="problem">{{.Failure}}</div>{{end}}
      {{if or .Since .Last}}<div class="dim">{{if .Since}}Since {{.Since}}{{end}}{{if and .Since .Last}} · {{end}}{{.Last}}</div>{{end}}
      {{if .Watching}}<div>{{.Watching}}</div>{{end}}
      {{if .Pictures}}<div>{{.Pictures}}</div>{{end}}
      {{if .Connecting}}<div class="dim">Reload this page in a moment to see how it went.</div>{{end}}
      {{with .NoBox}}{{template "nobox" .}}{{end}}
    </div>
    <div class="btns"><a class="btn" href="{{at .Change}}">Change</a>
      <details class="more"><summary class="btn">Remove</summary>
        <form method="post" action="{{at "/settings/camera/remove"}}"><input type="hidden" name="next" value="/settings"><input type="hidden" name="name" value="{{.Name}}">
          <p>Remove {{.Name}}? Its visits and pictures stay.</p><button>Yes, remove it</button></form>
      </details></div>
  </div>
  {{else}}<p>No camera yet. Add one to start seeing birds.</p>{{end}}
</section>

<section class="card" style="order:4">
  <h2>Sound</h2>
  <form method="post" action="{{at "/settings/sound"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label class="switch"><input type="checkbox" name="listen" value="on"{{if .SoundOn}} checked{{end}}> Listen for birds</label>
    <div class="dim">Birds are named from the sound of your cameras and microphones, on this box. Each camera's page has its own switch. What is heard is listed apart from what is seen. A short sound clip is kept for each bird heard, even when video clips are off, and is cleared by their age and room settings.</div>
    <label for="model">Name the sounds with</label>
    <select id="model" name="model">{{range .Models}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">The other model needs its own files in the models folder. A bird that is unlikely here has to be heard twice within 10 minutes before it is listed.</div>
    <button>Save sound</button>
  </form>
  {{if or .Sound .Tune}}<div class="sub">
  {{range .Sound}}<p class="status">{{.}}</p>{{end}}
  {{if .Tune}}<p><a class="btn" href="{{at "/sound"}}">Listen and tune</a></p>{{end}}
  </div>{{end}}
  <div class="sub">
  <div class="cardhead"><h3>Microphones</h3><a class="btn" href="{{at "/settings/mic"}}">Add a microphone</a></div>
  {{range .Mics}}<div class="cam">
    <div class="camtext">
      <div><b>{{.Name}}</b></div>
      <div class="dim">{{if .USB}}USB microphone on this computer ({{.Device}}){{else}}Network address{{end}}{{if not .Listen}} · not listened to{{end}}</div>
    </div>
    <div class="btns"><a class="btn" href="{{at "/settings/mic"}}?name={{.Name}}">Change</a>
      <details class="more"><summary class="btn">Remove</summary>
        <form method="post" action="{{at "/settings/mic/remove"}}"><input type="hidden" name="next" value="/settings"><input type="hidden" name="name" value="{{.Name}}">
          <p>Remove {{.Name}}? What it heard stays.</p><button>Yes, remove it</button></form>
      </details></div>
  </div>
  {{else}}<p class="dim">No separate microphone. A camera's own microphone is used through the camera.</p>{{end}}
  </div>
</section>

<section class="card" id="homeassistant" style="order:7">
  <h2>Home Assistant</h2>
  <p>{{.HA.Line}}</p>
  <form method="post" action="{{at "/settings/homeassistant"}}" class="stack" autocomplete="off"><input type="hidden" name="next" value="/settings">
    <input type="hidden" name="token" value="{{.HA.Token}}">
    <label class="switch"><input type="checkbox" name="on" value="on"{{if .HA.On}} checked{{end}}> Show LiferCam in Home Assistant</label>
    <div class="dim">LiferCam sends its latest bird, picture and numbers to your MQTT broker, and nowhere else.</div>
    <label for="ha-host">Address of the MQTT broker</label>
    <input id="ha-host" type="text" name="host" value="{{.HA.Host}}" placeholder="192.168.1.20" autocapitalize="none" spellcheck="false">
    <label for="ha-port">Port</label>
    <input id="ha-port" type="text" name="port" value="{{.HA.Port}}" inputmode="numeric">
    <label class="switch"><input type="checkbox" name="tls" value="on"{{if .HA.TLS}} checked{{end}}> Use an encrypted connection (TLS)</label>
    <label for="ha-user">User name</label>
    <input id="ha-user" type="text" name="user" value="{{.HA.User}}" autocomplete="off" autocapitalize="none" spellcheck="false">
    <label for="ha-pass">Password</label>
    <input id="ha-pass" type="password" name="password" autocomplete="new-password"{{if .HA.HasPassword}} placeholder="Leave empty to keep the current password"{{end}}>
    {{if .HA.HasPassword}}<div class="dim">Leave empty to keep the current password.</div>
    <label class="switch"><input type="checkbox" name="removepassword" value="on"> Remove the password</label>{{end}}
    <label for="ha-prefix">Discovery prefix</label>
    <input id="ha-prefix" type="text" name="prefix" value="{{.HA.Prefix}}" autocapitalize="none" spellcheck="false">
    <div class="dim">Leave it as homeassistant unless you changed it in Home Assistant.</div>
    <label for="ha-page">Address of the LiferCam page (optional)</label>
    <input id="ha-page" type="text" name="pageurl" value="{{.HA.PageURL}}" placeholder="http://192.168.1.20:8090" autocapitalize="none" spellcheck="false">
    <div class="dim">With it, Home Assistant gets links to each visit and its picture.</div>
    <label for="ha-proxy">Address of the Home Assistant machine (optional)</label>
    {{if .HA.ProxyFromFixed}}<input id="ha-proxy" type="text" value="{{.HA.ProxyFrom}}" disabled>
    <div class="dim">Set by -proxy-from when LiferCam was started.</div>{{else}}<input id="ha-proxy" type="text" name="proxyfrom" value="{{.HA.ProxyFrom}}" placeholder="192.168.1.5" autocapitalize="none" spellcheck="false">
    <div class="dim">Its IP address, so that the LiferCam Proxy app can show this page in Home Assistant.</div>{{end}}
    <div class="btns"><button>Save Home Assistant</button>
    <button formaction="{{at "/settings/homeassistant/test"}}">Test</button></div>
    {{if .HA.Result}}<p role="status"><b>{{.HA.Result}}</b></p>{{end}}
  </form>
  <form method="post" action="{{at "/settings/homeassistant/testalert"}}" class="stack sub"><input type="hidden" name="next" value="/settings">
    <div class="dim">See your alert fire without waiting for a bird. This sends one event, marked as a test, using the saved settings.</div>
    <button>Send a test alert</button>
  </form>
</section>

<section class="card" style="order:8">
  <h2>This box</h2>
  {{range .Behind}}<p class="problem">The box is falling behind on {{.}}: pictures are being dropped.</p>{{end}}
  <table>{{range .Box}}<tr><td>{{.Name}}</td><td>{{.Value}}</td></tr>{{end}}</table>
  <form method="post" action="{{at "/settings/log"}}" class="stack sub"><input type="hidden" name="next" value="/settings">
    <label for="loglevel">How much the program writes in its log</label>
    <select id="loglevel" name="level">{{range .Log}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">Choose Everything only while you look for a fault, then set it back: it makes the log much longer. Camera passwords are never written.</div>
    <button>Save the log setting</button>
  </form>
</section>
</div>

<div class="side">
<section class="card" style="order:2">
  <h2>Where the feeder is</h2>
  {{if .Place.PackMissing}}<p class="problem">The file of bird lists (places.pack) in the models folder is missing or cannot be read, so only Somewhere else can be chosen.</p>{{end}}
  <form method="post" action="{{at "/settings/place"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label for="place">Country and state or province</label>
    <select id="place" name="place">
      <option value=""{{if eq .Place.Current ""}} selected{{end}}>Somewhere else</option>
      {{range .Place.Groups}}<optgroup label="{{.Name}}">{{range .Choices}}<option value="{{.Value}}"{{if eq .Value $.Place.Current}} selected{{end}}>{{.Name}}</option>{{end}}</optgroup>{{end}}
    </select>
    <button>Save the place</button>
  </form>
  <p>{{.PlaceLine}}</p>
  <p class="dim">Only the country and state are used to name birds. LiferCam never needs your address.</p>
  {{if .Place.Credit}}<details><summary class="linkish">Where the bird lists come from</summary>
    {{range .Place.Credit}}<p class="dim">{{.}}</p>{{end}}
    {{if .Place.LicenseURL}}<p class="dim">Licence: <a href="{{.Place.LicenseURL}}" rel="noreferrer">{{.Place.LicenseURL}}</a></p>{{end}}
  </details>{{end}}
  {{template "whereExactly" .Where}}
</section>

<section class="card" style="order:3">
  <h2>Naming</h2>
  <p><b>Ask me before a new species counts</b><br><span class="dim">Always on. It waits on the Check page until you say yes.</span></p>
  <form method="post" action="{{at "/settings/naming"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label for="sure">Name a bird only when this sure</label>
    <select id="sure" name="sure">{{range .Sure}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">Below this it is listed as not named, with its best guess.</div>
    <label for="gap">One visit ends after the bird is gone for</label>
    <select id="gap" name="gap">{{range .Gap}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">A hop out of view shorter than this stays the same visit. Saving starts the cameras again.</div>
    <button>Save naming</button>
  </form>
</section>

<section class="card" style="order:5">
  <h2>About the birds</h2>
  <form method="post" action="{{at "/settings/about"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label class="switch"><input type="checkbox" name="speciesinfo" value="on"{{if .AboutOn}} checked{{end}}> Get a text and photos about each bird</label>
    <div class="dim">When you open a bird's page for the first time, LiferCam asks Wikipedia and iNaturalist for a short text and photos of that species. They see the species' name and this box's internet address. Nothing about your feeder, your pictures or your visits is sent. What comes back is kept on this box.</div>
    <div class="dim">The photo files come from iNaturalist's store on Amazon's servers, which sees the same address. When off, nothing is asked; what was fetched before is still shown.</div>
    <button>Save this</button>
  </form>
</section>

<section class="card" style="order:6">
  <h2>Keeping</h2>
  <form method="post" action="{{at "/settings/keeping"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label for="days">Keep pictures for</label>
    <select id="days" name="days">{{range .Keep}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">Older pictures are cleared for good, but each visit's best picture is kept unless the choice below clears it.</div>
    <label for="unnamed">Keep pictures of birds that were not named for</label>
    <select id="unnamed" name="unnamed">{{range .Unnamed}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">After this many days every picture and the clip of a bird with no name are cleared, the best picture too.</div>
    <div class="dim">A visit you keep for good, and the first and newest visit of each species, lose nothing.</div>
    <div class="dim">A bird left unnamed because it was never recorded in your state keeps all its pictures until you answer on Check.</div>
    <button>Save keeping</button>
  </form>
  {{if .Space}}<p>{{.Space}}</p>{{end}}
  <p>Pictures and the database are kept in <code style="overflow-wrap:anywhere">{{.Folder}}</code>. {{.Database}}</p>
  <p class="dim">The folder is chosen when the program is started (<code>-data</code>, or the volume in the Compose file).</p>
  <div class="sub">
  <h3>Video clips</h3>
  <form method="post" action="{{at "/settings/clips"}}" class="stack"><input type="hidden" name="next" value="/settings">
    <label class="switch"><input type="checkbox" name="clips" value="on"{{if .ClipsOn}} checked{{end}}> Save a video clip of each visit</label>
    <div class="dim">A clip is up to about 30 seconds from the camera's large stream, with sound, a few MB to a few tens of MB each. A camera with only one stream makes no clips.</div>
    <label for="room">Clips may use up to</label>
    <select id="room" name="room">{{range .ClipRoom}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <div class="dim">When clips need more, the oldest go first. Kept clips are not cleared, but they count.</div>
    <label for="clipdays">Keep clips for</label>
    <select id="clipdays" name="clipdays">{{range .ClipDays}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
    <label for="clipfolder">Folder for clips (leave empty to keep them with the pictures)</label>
    {{if .ClipFolderFixed}}<input id="clipfolder" type="text" value="{{.ClipFolder}}" disabled>
    <div class="dim">The folder was chosen when the program was started (<code>-clip-folder</code>).</div>
    {{else}}<input id="clipfolder" type="text" name="folder" value="{{.ClipFolder}}" autocapitalize="none" spellcheck="false">
    <div class="dim">The folder must already exist and be mounted on this machine (in Docker, in the container). Clips saved before stay where they are.</div>{{end}}
    {{if .ClipFolderAway}}<div class="dim">LiferCam cannot reach that folder now. New clips are kept with the pictures until it can.</div>{{end}}
    <button>Save clips</button>
  </form>
  {{if .ClipSpace}}<p>{{.ClipSpace}}</p>{{end}}
  </div>
</section>
</div>
</div>{{end}}
<p><a href="{{at "/notices"}}">Open-source notices</a></p>
{{with .About}}<p class="dim">{{.}}</p>{{end}}
`+foot)

// boxStepTmpl is step 2 of adding a camera.
var boxStepTmpl = mk("boxstep", windowTmpl+head+`
<div class="narrow">
<h1>Step 2 of 2: Where to look</h1>
<p class="dim">The {{.Window.Camera}} camera is added.</p>
</div>
{{template "window" .}}
`+foot)

var cameraTmpl = mk("camera", areasTmpl+windowTmpl+head+`
<p><a href="{{at "/settings"}}">&lsaquo; Settings</a></p>
{{if .Off}}<p>This copy only shows earlier days, so there is nothing to set up here.</p>{{else}}
<div class="narrow">
<h1>{{.Title}}</h1>
<p class="dim">Any camera that gives an RTSP stream works.</p>
{{if .F.Missing}}<p class="problem" role="alert">{{.F.Missing}}</p>{{end}}
{{if .F.Problem}}<p class="problem" role="alert">{{.F.Problem}}</p>{{end}}
<form method="post" action="{{at "/settings/camera/test"}}" class="stack" id="camform">
  <input type="hidden" name="original" value="{{.F.Original}}"><input type="hidden" name="token" value="{{.F.Token}}">
  <label for="cam-name">Name</label>
  <input id="cam-name" type="text" name="name" value="{{.F.Name}}" maxlength="40" autocomplete="off">
  <label for="cam-brand">Brand</label>
  <select id="cam-brand" name="brand">{{range .Brands}}<option value="{{.Value}}"{{if .On}} selected{{end}}>{{.Text}}</option>{{end}}</select>
  <div class="dim" data-brand="tapo">Tapo cameras need a separate "camera account", made in the Tapo app. Use its user name and password here.</div>
  <div class="stack" data-brand="named">
    <label for="cam-ip">Camera's address on your network</label>
    <input id="cam-ip" type="text" name="address" value="{{.F.Address}}" placeholder="192.168.1.40" autocomplete="off" autocapitalize="none" spellcheck="false">
  </div>
  <div class="stack" data-brand="other">
    <label for="cam-small">Address of the stream to watch (for Other)</label>
    <input id="cam-small" type="text" name="smallurl" value="{{.F.SmallURL}}" placeholder="rtsp://" autocomplete="off" autocapitalize="none" spellcheck="false">
    {{if .F.KeepSmall}}<div class="dim">The address holds a password, so it is not shown. Leave empty to keep it.</div>{{end}}
    <label for="cam-large">Address of the large stream (optional, for Other)</label>
    <input id="cam-large" type="text" name="largeurl" value="{{.F.LargeURL}}" placeholder="rtsp://" autocomplete="off" autocapitalize="none" spellcheck="false">
    {{if .F.KeepLarge}}<div class="dim">The address holds a password, so it is not shown. Leave empty to keep it.</div>{{end}}
  </div>
  <label for="cam-user">User name</label>
  <input id="cam-user" type="text" name="user" value="{{.F.User}}" autocomplete="off" autocapitalize="none" spellcheck="false">
  <label for="cam-pass">Password</label>
  <input id="cam-pass" type="password" name="password" autocomplete="new-password"{{if .F.HasPassword}} placeholder="Leave empty to keep the current password"{{end}}>
  {{if .F.HasPassword}}<div class="dim">Leave empty to keep the current password.</div>{{end}}
  <div class="dim">The password is kept on this box only and is never shown again.</div>
  <button>Test the camera</button>
  <div class="dim" id="testing" role="status"></div>

  {{with .F.Result}}{{if .OK}}<div class="card stack">
    <b class="goodtext">The camera answered</b>
    {{if $.Still}}<img class="still" src="{{at $.Still}}" alt="A picture from the camera">{{end}}
    {{range $.Streams}}<div><b>{{.Title}}</b><div class="dim">{{.About}}</div></div>{{end}}
    <div class="dim">{{$.Sound}}</div>
    {{range .Notes}}<div class="dim">{{.}}</div>{{end}}
  </div>
  <button class="primary" formaction="{{at "/settings/camera/save"}}">{{$.Button}}</button>
  {{else}}<p class="problem" role="alert">{{.Failure}}</p>{{end}}{{end}}
</form>
{{if .F.Original}}<form method="post" action="{{at "/settings/camera/listen"}}" class="stack"><input type="hidden" name="next" value="/settings"><input type="hidden" name="name" value="{{.F.Original}}">
  <label class="switch"><input type="checkbox" name="listen" value="on"{{if .F.Listen}} checked{{end}}> Listen to this camera's sound</label>
  <div class="dim">For birds heard. Saving starts this camera again. Listen for birds in Settings must be on too.</div>
  <button>Save listening</button>
</form>{{end}}
{{if .Question}}<details class="more"><summary class="btn">Remove this camera</summary>
  <form method="post" action="{{at "/settings/camera/remove"}}"><input type="hidden" name="next" value="/settings"><input type="hidden" name="name" value="{{.F.Original}}">
    <p>{{.Question}}</p><button>Yes, remove it</button></form></details>{{end}}
</div>
{{template "window" .}}
{{template "areas" .}}
<script>
(function(){
var brand=document.getElementById("cam-brand"),form=document.getElementById("camform");
function show(){var b=brand.value;document.querySelectorAll("[data-brand]").forEach(function(e){
var w=e.getAttribute("data-brand");e.hidden=w==="named"?b==="other":w!==b})}
brand.addEventListener("change",show);show();
form.addEventListener("submit",function(e){if(!e.submitter||!e.submitter.hasAttribute("formaction"))
document.getElementById("testing").textContent="Testing the camera. This can take half a minute."});
})();
</script>{{end}}
`+foot)
