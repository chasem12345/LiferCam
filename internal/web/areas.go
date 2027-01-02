package web

// Named areas of a camera's picture ("Feeder", "Bath"), drawn on its Settings
// page over the picture it sends now. A visit is told which one it was in.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"lifercam/internal/core"
)

func (s *Server) areaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /settings/areas.js", s.areasScript)
	mux.HandleFunc("POST /settings/camera/areas", private(s.guard(s.needSetup(s.saveAreas))))
}

// areaEditor is the areas part of a camera's page.
type areaEditor struct {
	Camera, Still, JSON string
	Saved               bool
	Names               string // the saved names, for a browser without scripts
}

func (s *Server) areaEditor(r *http.Request, camera string) *areaEditor {
	list := s.Setup.CameraAreas(camera)
	if list == nil {
		list = []core.Area{}
	}
	raw, _ := json.Marshal(list)
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	e := &areaEditor{Camera: camera, JSON: string(raw), Saved: r.URL.Query().Get("done") == "areas", Names: strings.Join(names, ", ")}
	if s.Live != nil {
		e.Still = "/live/" + url.PathEscape(camera) + "/still.jpg"
	}
	return e
}

func (s *Server) saveAreas(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	var list []core.Area
	if err := json.Unmarshal([]byte(r.PostFormValue("areas")), &list); err != nil {
		s.refuse(w, r, "Those areas could not be read, so nothing was changed.")
		return
	}
	if err := s.Setup.SetAreas(name, list); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	redirect(w, r, "/settings/camera?"+url.Values{"name": {name}, "done": {"areas"}}.Encode()+"#areas")
}

func (s *Server) areasScript(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	w.Write([]byte(areasJS)) //nolint:errcheck // the browser has gone
}

const areasTmpl = `{{define "areas"}}{{with .Areas}}
<style>
.stage { position: relative; max-width: 640px; touch-action: none; user-select: none; -webkit-user-select: none; cursor: crosshair; border-radius: 10px; overflow: hidden; background: #1b1f1c; aspect-ratio: 16 / 9; }
.stage img { width: 100%; height: 100%; display: block; pointer-events: none; }
.area { position: absolute; border: 2px solid #fff; box-shadow: 0 0 0 1px #000, inset 0 0 0 1px #000; background: #7fc29b33; cursor: move; }
.area span { position: absolute; left: 0; top: 0; max-width: 100%; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; background: #000b; color: #fff; font-size: 12px; padding: 1px 5px; pointer-events: none; }
.area i { position: absolute; width: 36px; height: 36px; right: -12px; bottom: -12px; cursor: nwse-resize; }
.area i::after { content: ""; position: absolute; left: 11px; top: 11px; width: 14px; height: 14px; background: #fff; border: 1px solid #000; border-radius: 3px; }
.arearow { display: flex; flex-wrap: wrap; gap: 8px; margin: 8px 0; }
.arearow input[type=text] { flex: 1; min-width: 0; }
.arearow .presets { flex-basis: 100%; display: flex; flex-wrap: wrap; gap: 6px; }
.arearow .presets button { min-height: 36px; padding: 4px 12px; font-size: 14px; border-radius: 999px; }
.arearow .presets button[aria-pressed=true] { border-color: var(--accent); background: var(--soft); }
</style>
<section class="card narrow" id="areas" style="margin-top:16px">
<h2>Areas on the picture</h2>
<p class="dim">Drag on the picture to draw a box, then name it: Feeder, Bath, Ground. Each new visit says which one the bird was in. Where boxes overlap, the smaller one wins.</p>
{{if .Saved}}<p class="goodtext" role="status">The areas are saved. They apply to new visits.</p>{{end}}
<noscript><p class="problem">Drawing areas needs JavaScript, which is off in this browser.{{if .Names}} Saved areas: {{.Names}}.{{end}}</p></noscript>
<form method="post" action="{{at "/settings/camera/areas"}}" id="areaform" data-still="{{at .Still}}" data-areas="{{.JSON}}" hidden>
  <input type="hidden" name="name" value="{{.Camera}}"><input type="hidden" name="areas" id="areadata">
  <input type="hidden" name="next" value="/settings">
  <div class="stage" id="stage"><img id="areapic" alt="The picture from the camera"></div>
  <p class="dim" id="areanote" role="status"></p>
  <div id="arealist"></div>
  <div class="btns"><button type="button" id="areaadd">Add an area</button><button class="primary">Save areas</button></div>
</form>
</section>
<script src="{{at "/settings/areas.js"}}"></script>
{{end}}{{end}}`

// areasJS draws, moves, resizes, renames and removes the boxes with pointer
// events, so a mouse, a pen and a finger are one and the same.
const areasJS = `"use strict";
(function () {
  var MAX = 8, MIN = 0.02, PRESETS = ["Feeder", "Bath", "Ground"];
  var form = document.getElementById("areaform");
  var stage = document.getElementById("stage"), img = document.getElementById("areapic");
  var list = document.getElementById("arealist"), note = document.getElementById("areanote");
  var add = document.getElementById("areaadd");
  var areas = JSON.parse(form.dataset.areas);
  var drag = null;
  form.hidden = false;

  function clamp(v) { return Math.min(1, Math.max(0, v)); }
  function round(v) { return Math.round(v * 10000) / 10000; }

  function nextName() {
    var names = PRESETS, used = areas.map(function (a) { return a.name.toLowerCase(); });
    for (var i = 0; i < names.length; i++) if (used.indexOf(names[i].toLowerCase()) < 0) return names[i];
    var n = areas.length + 1;
    while (used.indexOf("area " + n) >= 0) n++;
    return "Area " + n;
  }

  function place(a, el) {
    el.style.left = a.x0 * 100 + "%";
    el.style.top = a.y0 * 100 + "%";
    el.style.width = (a.x1 - a.x0) * 100 + "%";
    el.style.height = (a.y1 - a.y0) * 100 + "%";
    el.firstChild.textContent = a.name;
  }

  function box(a) {
    var el = document.createElement("div");
    el.className = "area";
    el.appendChild(document.createElement("span"));
    el.appendChild(document.createElement("i"));
    a.el = el;
    place(a, el);
    stage.appendChild(el);
  }

  function rows() {
    list.textContent = "";
    areas.forEach(function (a, n) {
      var row = document.createElement("div");
      row.className = "arearow";
      var input = document.createElement("input");
      input.type = "text";
      input.value = a.name;
      input.maxLength = 30;
      input.required = true;
      input.setAttribute("aria-label", "Name of area " + (n + 1));
      // The usual names are buttons, not a datalist: phones draw a datalist
      // see-through over the page.
      var presets = document.createElement("div");
      presets.className = "presets";
      presets.setAttribute("role", "group");
      presets.setAttribute("aria-label", "Quick names for area " + (n + 1));
      function pressed() {
        Array.prototype.forEach.call(presets.children, function (b) {
          b.setAttribute("aria-pressed", String(b.textContent.toLowerCase() === input.value.trim().toLowerCase()));
        });
      }
      PRESETS.forEach(function (name) {
        var b = document.createElement("button");
        b.type = "button";
        b.textContent = name;
        b.addEventListener("click", function () {
          input.value = name;
          a.name = name;
          place(a, a.el);
          pressed();
        });
        presets.appendChild(b);
      });
      input.addEventListener("input", function () { a.name = input.value; place(a, a.el); pressed(); });
      var del = document.createElement("button");
      del.type = "button";
      del.textContent = "Remove";
      del.addEventListener("click", function () {
        a.el.remove();
        areas.splice(areas.indexOf(a), 1);
        rows();
      });
      row.appendChild(input);
      row.appendChild(del);
      row.appendChild(presets);
      pressed();
      list.appendChild(row);
    });
    add.disabled = areas.length >= MAX;
  }

  function at(e) {
    var r = stage.getBoundingClientRect();
    return { x: clamp((e.clientX - r.left) / r.width), y: clamp((e.clientY - r.top) / r.height) };
  }

  stage.addEventListener("pointerdown", function (e) {
    if (drag || e.button > 0) return;
    var p = at(e), el = e.target.closest(".area");
    var a = el && areas.filter(function (x) { return x.el === el; })[0];
    if (a) {
      drag = { a: a, kind: e.target.tagName === "I" ? "size" : "move", from: p, was: { x0: a.x0, y0: a.y0, x1: a.x1, y1: a.y1 } };
    } else {
      if (areas.length >= MAX) { note.textContent = "A camera can have at most " + MAX + " areas."; return; }
      a = { name: "", x0: p.x, y0: p.y, x1: p.x, y1: p.y };
      areas.push(a);
      box(a);
      drag = { a: a, kind: "draw", from: p };
    }
    drag.id = e.pointerId;
    stage.setPointerCapture(e.pointerId);
    e.preventDefault();
  });

  stage.addEventListener("pointermove", function (e) {
    if (!drag || e.pointerId !== drag.id) return;
    var p = at(e), a = drag.a, was = drag.was, from = drag.from;
    if (drag.kind === "draw") {
      a.x0 = Math.min(from.x, p.x); a.x1 = Math.max(from.x, p.x);
      a.y0 = Math.min(from.y, p.y); a.y1 = Math.max(from.y, p.y);
    } else if (drag.kind === "move") {
      var w = was.x1 - was.x0, h = was.y1 - was.y0;
      a.x0 = Math.min(1 - w, Math.max(0, was.x0 + p.x - from.x)); a.x1 = a.x0 + w;
      a.y0 = Math.min(1 - h, Math.max(0, was.y0 + p.y - from.y)); a.y1 = a.y0 + h;
    } else {
      a.x1 = clamp(Math.max(was.x0 + MIN, was.x1 + p.x - from.x));
      a.y1 = clamp(Math.max(was.y0 + MIN, was.y1 + p.y - from.y));
    }
    place(a, a.el);
  });

  function end(e) {
    if (!drag || e.pointerId !== drag.id) return;
    var a = drag.a;
    if (drag.kind === "draw") {
      if (a.x1 - a.x0 < MIN || a.y1 - a.y0 < MIN) {
        a.el.remove();
        areas.splice(areas.indexOf(a), 1);
      } else {
        a.name = nextName();
        place(a, a.el);
        rows();
      }
    }
    drag = null;
  }
  stage.addEventListener("pointerup", end);
  stage.addEventListener("pointercancel", end);

  add.addEventListener("click", function () {
    if (areas.length >= MAX) return;
    var a = { name: nextName(), x0: 0.3, y0: 0.3, x1: 0.7, y1: 0.7 };
    areas.push(a);
    box(a);
    rows();
  });

  form.addEventListener("submit", function () {
    document.getElementById("areadata").value = JSON.stringify(areas.map(function (a) {
      return { name: a.name, x0: round(a.x0), y0: round(a.y0), x1: round(a.x1), y1: round(a.y1) };
    }));
  });

  // The picture, with its own shape; without one the boxes can still be
  // renamed and removed.
  var tries = 0;
  img.addEventListener("load", function () {
    stage.style.aspectRatio = img.naturalWidth + " / " + img.naturalHeight;
    note.textContent = "";
  });
  img.addEventListener("error", function () {
    img.hidden = true;
    note.textContent = "No picture from the camera yet.";
    if (++tries < 10) setTimeout(load, 2000);
  });
  function load() { img.hidden = false; img.src = form.dataset.still + "?t=" + Date.now(); }
  if (form.dataset.still) load();
  else note.textContent = "This copy watches no camera, so there is no picture.";

  areas.forEach(box);
  rows();
})();
`
