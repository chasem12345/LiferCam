package web

// "Where to look": the parts of a camera's picture birds are looked for in,
// drawn as boxes on the camera's Settings page, or typed as four numbers a box
// where there are no scripts. It is also step 2 of adding a camera, and the
// pages suggest it for a camera that has no box.

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"lifercam/internal/core"
)

func (s *Server) windowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /settings/window.js", s.windowScript)
	mux.HandleFunc("POST /settings/camera/window", private(s.guard(s.needSetup(s.saveWindow))))
	mux.HandleFunc("GET /settings/camera/where", private(s.needSetup(s.boxStepPage)))
	mux.HandleFunc("POST /settings/camera/wholepicture", private(s.guard(s.needSetup(s.keepWholePicture))))
}

// noBox is the notice for a camera that looks at the whole picture.
type noBox struct{ Name, Link, Next string }

// noBoxFor is the notice for a camera, on the page at next.
func noBoxFor(name, next string) noBox {
	return noBox{Name: name, Link: "/settings/camera?" + url.Values{"name": {name}}.Encode() + "#where", Next: next}
}

// noBoxes are the notices of the day page at next.
func (s *Server) noBoxes(next string) []noBox {
	if s.Setup == nil {
		return nil
	}
	var out []noBox
	for _, name := range s.Setup.Unboxed() {
		out = append(out, noBoxFor(name, next))
	}
	return out
}

func (s *Server) keepWholePicture(w http.ResponseWriter, r *http.Request) {
	if err := s.Setup.KeepWholePicture(r.PostFormValue("name")); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	redirectBack(w, r)
}

func (s *Server) boxStepPage(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.NotFound(w, r)
		return
	}
	if _, err := s.Setup.Form(name, ""); errors.Is(err, ErrNoCamera) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	pg, err := s.page(r, "Where to look · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	e := s.windowEditor(r, name)
	e.Step, e.Saved = true, ""
	e.Next = "/settings/camera/where?" + url.Values{"name": {name}}.Encode()
	render(w, r, boxStepTmpl, struct {
		Page
		Window *windowEditor
	}{pg, e})
}

// windowEditor is the "Where to look" part of a camera's page.
type windowEditor struct {
	Camera, Still string
	// Rows are the boxes; a camera that looks at the whole picture has one that
	// is all of it.
	Rows      []windowRow
	Spare     int       // the number of an empty row for one more box, 0 for none
	Blank     windowRow // what the script copies for a new box
	Max       int
	FromLarge bool   // cut the boxes from the large stream
	HasLarge  bool   // there is a large stream to cut them from
	Saved     string // the confirmation, "" for none
	Step      bool   // step 2 of adding a camera
	Next      string // where a refusal goes back to
}

// windowRow is one box in percent of the picture.
type windowRow struct {
	N                        int
	Left, Top, Right, Bottom string
}

func windowPercent(share float64) string {
	return strconv.FormatFloat(math.Round(share*10000)/100, 'f', -1, 64)
}

// windowShare is a side as fine as the page writes it: hundredths of a percent.
func windowShare(percent float64) float64 { return math.Round(percent*100) / 10000 }

func anyFromLarge(list []core.Window) bool {
	return slices.ContainsFunc(list, func(w core.Window) bool { return w.FromLarge })
}

func (s *Server) windowEditor(r *http.Request, camera string) *windowEditor {
	all := s.Setup.CameraWindows(camera)
	e := &windowEditor{Camera: camera, Max: core.MaxWindows, HasLarge: s.Setup.CameraHasLarge(camera), Next: "/settings"}
	// The large stream is the better choice, so it is ticked until boxes say
	// otherwise.
	e.FromLarge = anyFromLarge(all) || len(all) == 0 && e.HasLarge
	shown := all
	if len(shown) == 0 {
		shown = []core.Window{{X1: 1, Y1: 1}}
	}
	for i, w := range shown {
		e.Rows = append(e.Rows, windowRow{N: i + 1, Left: windowPercent(w.X0), Top: windowPercent(w.Y0), Right: windowPercent(w.X1), Bottom: windowPercent(w.Y1)})
	}
	if len(all) > 0 && len(all) < core.MaxWindows {
		e.Spare = len(all) + 1
	}
	switch r.URL.Query().Get("done") {
	case "window":
		e.Saved = "Saved. LiferCam looks for birds inside the box."
		if len(all) > 1 {
			e.Saved = "Saved. LiferCam looks for birds inside the boxes."
		}
	case "wholepicture":
		e.Saved = "Saved. LiferCam looks for birds in the whole picture."
	}
	if s.Live != nil {
		e.Still = "/live/" + url.PathEscape(camera) + "/still.jpg"
	}
	return e
}

// postedWindows reads the boxes of the form: left, top, right and bottom, once
// for each box. A row left wholly empty is no box. The error is plain words for
// the page.
func postedWindows(r *http.Request) ([]core.Window, error) {
	bad := errors.New("Give all four sides of each box as numbers from 0 to 100. Nothing was changed.")
	names := [4]string{"left", "top", "right", "bottom"}
	var sides [4][]string
	for i, name := range names {
		sides[i] = r.PostForm[name]
		if len(sides[i]) != len(sides[0]) {
			return nil, bad
		}
	}
	var list []core.Window
	for row := range sides[0] {
		var text [4]string
		for i := range text {
			text[i] = strings.TrimSpace(sides[i][row])
		}
		if text == [4]string{} {
			continue
		}
		var v [4]float64
		for i := range text {
			n, err := strconv.ParseFloat(text[i], 64)
			if err != nil {
				return nil, bad
			}
			v[i] = windowShare(n)
		}
		box := core.Window{X0: v[0], Y0: v[1], X1: v[2], Y1: v[3]}
		if box == (core.Window{}) {
			return nil, errors.New("That box has no size. Nothing was changed.")
		}
		list = append(list, box)
	}
	// The page says so when the last box was deleted. No box by any other road
	// is a slip, not a wish for the whole picture.
	if len(list) == 0 && r.PostFormValue("none") == "" {
		return nil, bad
	}
	return list, nil
}

// keepSaved gives a box that was sent back as it was shown its saved sides,
// which can be finer than the page writes them, and its own mark for the large
// stream. So saving a page nobody touched changes nothing.
func keepSaved(list, saved []core.Window, fromLarge bool) {
	shown := func(share float64) float64 { return windowShare(math.Round(share*10000) / 100) }
	same := fromLarge == anyFromLarge(saved)
	for i, box := range list {
		list[i].FromLarge = fromLarge
		for _, w := range saved {
			if shown(w.X0) == box.X0 && shown(w.Y0) == box.Y0 && shown(w.X1) == box.X1 && shown(w.Y1) == box.Y1 {
				list[i] = w
				if !same {
					list[i].FromLarge = fromLarge
				}
				break
			}
		}
	}
}

func (s *Server) saveWindow(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	var list []core.Window // none for the whole picture
	if r.PostFormValue("whole") == "" {
		var err error
		if list, err = postedWindows(r); err != nil {
			s.refuse(w, r, err.Error())
			return
		}
		keepSaved(list, s.Setup.CameraWindows(name), r.PostFormValue("fromlarge") != "")
	}
	if err := s.Setup.SetWindows(name, list); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	// The whole-picture button, or every box deleted, is a choice: the pages no
	// longer suggest a box.
	if r.PostFormValue("whole") != "" || len(list) == 0 {
		if err := s.Setup.KeepWholePicture(name); err != nil {
			s.refuse(w, r, err.Error())
			return
		}
	}
	done := "window"
	if len(list) == 0 || len(list) == 1 && list[0].Whole() {
		done = "wholepicture"
	}
	if r.PostFormValue("step") != "" {
		switch {
		case done == "wholepicture":
			s.done(w, r, "addedwhole")
		case len(list) > 1:
			s.done(w, r, "addedboxes")
		default:
			s.done(w, r, "addedbox")
		}
		return
	}
	redirect(w, r, "/settings/camera?"+url.Values{"name": {name}, "done": {done}}.Encode()+"#where")
}

func (s *Server) windowScript(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	w.Write([]byte(windowJS)) //nolint:errcheck // the browser has gone
}

const windowTmpl = `{{define "windowrow"}}<fieldset class="wrow">
  <legend>Box {{if .N}}{{.N}}{{end}}</legend>
  <div class="sides">
    <label>Left, percent<input type="number" name="left" value="{{.Left}}" min="0" max="100" step="any"></label>
    <label>Top, percent<input type="number" name="top" value="{{.Top}}" min="0" max="100" step="any"></label>
    <label>Right, percent<input type="number" name="right" value="{{.Right}}" min="0" max="100" step="any"></label>
    <label>Bottom, percent<input type="number" name="bottom" value="{{.Bottom}}" min="0" max="100" step="any"></label>
  </div>
  <button type="button" class="wdel" hidden>Delete box {{if .N}}{{.N}}{{end}}</button>
</fieldset>{{end}}
{{define "window"}}{{with .Window}}
<style>
#wstage { position: relative; max-width: 640px; touch-action: none; user-select: none; -webkit-user-select: none; cursor: crosshair; border-radius: 10px; overflow: hidden; background: #1b1f1c; aspect-ratio: 16 / 9; }
#wstage[hidden] { display: none; }
#wstage img, #wshade { width: 100%; height: 100%; display: block; pointer-events: none; }
#wshade { position: absolute; left: 0; top: 0; }
.wbox { position: absolute; box-sizing: border-box; border: 2px solid #fff; box-shadow: 0 0 0 1px #000, inset 0 0 0 1px #000; cursor: move; }
.wbox:focus { outline: 3px solid #ffd54a; outline-offset: -5px; }
.wbox span { position: absolute; left: 50%; top: 50%; transform: translate(-50%, -50%); background: #000b; color: #fff; font-size: 14px; border-radius: 4px; padding: 1px 8px; pointer-events: none; }
.wbox i { position: absolute; width: 36px; height: 36px; }
.wbox i::after { content: ""; position: absolute; left: 11px; top: 11px; width: 14px; height: 14px; background: #fff; border: 1px solid #000; border-radius: 3px; box-sizing: border-box; }
.wbox i[data-c="n"], .wbox i[data-c="s"], .wbox i[data-c="w"], .wbox i[data-c="e"] { width: 28px; height: 28px; }
.wbox i[data-c="n"]::after, .wbox i[data-c="s"]::after, .wbox i[data-c="w"]::after, .wbox i[data-c="e"]::after { left: 9px; top: 9px; width: 10px; height: 10px; }
.wbox i[data-c="n"] { left: calc(50% - 14px); top: -6px; cursor: ns-resize; }
.wbox i[data-c="s"] { left: calc(50% - 14px); bottom: -6px; cursor: ns-resize; }
.wbox i[data-c="w"] { top: calc(50% - 14px); left: -6px; cursor: ew-resize; }
.wbox i[data-c="e"] { top: calc(50% - 14px); right: -6px; cursor: ew-resize; }
.wbox i[data-c="nw"] { left: -6px; top: -6px; cursor: nwse-resize; }
.wbox i[data-c="ne"] { right: -6px; top: -6px; cursor: nesw-resize; }
.wbox i[data-c="sw"] { left: -6px; bottom: -6px; cursor: nesw-resize; }
.wbox i[data-c="se"] { right: -6px; bottom: -6px; cursor: nwse-resize; }
.wrow { border: 1px solid var(--line); border-radius: 8px; margin: 8px 0; padding: 4px 10px 8px; }
.sides { display: flex; flex-wrap: wrap; gap: 8px; margin: 4px 0; }
.sides label { display: flex; flex-direction: column; }
.sides input { width: 7em; }
</style>
<section class="card narrow" id="where" style="margin-top:16px">
{{if .Step}}<p>Draw one box around your feeders. A smaller box makes small birds bigger for the finder, so it finds more of them. Birds outside the box are not seen. You can change it any time on the camera's page.</p>
<p class="dim">A box is at least a quarter of the picture wide and high.</p>
{{else}}<h2>Where to look</h2>
<p class="dim">LiferCam looks for birds only inside the boxes. A smaller box makes small birds easier to find, because the finder sees them larger. Birds outside every box are not seen.</p>
<p class="dim">Draw one box for each place birds come to, up to {{.Max}}. Boxes may overlap, and a bird seen in two boxes is counted once. Each box is at least a quarter of the picture wide and high, and each one needs more processor time.</p>{{end}}
{{if .Saved}}<p class="goodtext" role="status">{{.Saved}}</p>{{end}}
<form method="post" action="{{at "/settings/camera/window"}}" id="windowform" data-still="{{if .Still}}{{at .Still}}{{end}}" data-max="{{.Max}}">
  <input type="hidden" name="name" value="{{.Camera}}"><input type="hidden" name="next" value="{{.Next}}">
  {{if .Step}}<input type="hidden" name="step" value="1">{{end}}
  <input type="hidden" name="none" id="wnone" value="">
  <div id="wstage" hidden><img id="wpic" alt="The picture from the camera"><canvas id="wshade" width="1000" height="1000"></canvas></div>
  <p class="dim" id="wnote" role="status">{{if not .Still}}There is no picture yet. The box can still be typed as numbers.{{end}}</p>
  <div id="wrows">
    {{range .Rows}}{{template "windowrow" .}}{{end}}
    {{if .Spare}}<noscript><p class="dim">For one more box, fill in the next four. To delete a box, empty its four.</p>
      <fieldset class="wrow"><legend>Box {{.Spare}}</legend><div class="sides">
        <label>Left, percent<input type="number" name="left" min="0" max="100" step="any"></label>
        <label>Top, percent<input type="number" name="top" min="0" max="100" step="any"></label>
        <label>Right, percent<input type="number" name="right" min="0" max="100" step="any"></label>
        <label>Bottom, percent<input type="number" name="bottom" min="0" max="100" step="any"></label>
      </div></fieldset></noscript>{{end}}
  </div>
  <p class="dim" id="wempty" role="status" hidden>There is no box, so LiferCam will look at the whole picture.</p>
  <p id="wmore" hidden><button type="button" id="wadd">Add a box</button> <span class="dim" id="wfull" hidden>A camera can have at most {{.Max}} boxes.</span></p>
  <template id="wblank">{{template "windowrow" .Blank}}</template>
  {{if .HasLarge}}<p><label><input type="checkbox" name="fromlarge" value="1"{{if .FromLarge}} checked{{end}}> Cut the boxes from the large stream</label><br>
  <span class="dim">The finder then sees the boxes in real detail and finds more small birds. It costs about half a processor core more for each camera.</span></p>
  {{else}}{{if .FromLarge}}<input type="hidden" name="fromlarge" value="1">{{end}}<p class="dim">This camera has no large stream, so the boxes are cut from the stream LiferCam watches.</p>{{end}}
  <div class="dim">Saving starts this camera again.</div>
  <div class="btns"><button class="primary">Save</button><button name="whole" value="1" formnovalidate>{{if .Step}}Skip: look at the whole picture{{else}}Look at the whole picture{{end}}</button></div>
</form>
</section>
<script src="{{at "/settings/window.js"}}"></script>
{{end}}{{end}}`

// noBoxTmpl is the notice for a camera with no box, on Settings and Today.
const noBoxTmpl = `{{define "nobox"}}<p>The {{.Name}} camera looks at the whole picture. Drawing a box around your feeders usually finds about twice as many small birds.</p>
<div class="btns"><a class="btn" href="{{at .Link}}">Draw a box</a>
<form method="post" action="{{at "/settings/camera/wholepicture"}}"><input type="hidden" name="name" value="{{.Name}}"><input type="hidden" name="next" value="{{.Next}}"><button>Don't show again</button></form></div>{{end}}`

// windowJS puts the boxes on the picture, to be drawn, moved and resized with
// pointer events, so a mouse, a pen and a finger are one and the same. The
// number fields stay what is sent; the boxes only write them, and a box nobody
// moved keeps its numbers as they came.
const windowJS = `"use strict";
(function () {
  var MIN = 25, SLIP = 3, STEP = 1;
  var form = document.getElementById("windowform");
  var stage = document.getElementById("wstage"), img = document.getElementById("wpic");
  var shade = document.getElementById("wshade"), note = document.getElementById("wnote");
  var rows = document.getElementById("wrows"), blank = document.getElementById("wblank");
  var add = document.getElementById("wadd"), full = document.getElementById("wfull");
  var empty = document.getElementById("wempty"), none = document.getElementById("wnone");
  var MAX = parseInt(form.dataset.max, 10);
  var boxes = [], drag = null;

  function num(el, or) { var v = parseFloat(el.value); return isFinite(v) ? Math.min(100, Math.max(0, v)) : or; }
  function field(b, name) { return b.row.querySelector("input[name=" + name + "]"); }
  function read(b) { return { l: num(field(b, "left"), 0), t: num(field(b, "top"), 0), r: num(field(b, "right"), 100), b: num(field(b, "bottom"), 100) }; }
  function round(v) { return Math.round(v * 10) / 10; }
  function write(b, w) {
    field(b, "left").value = round(w.l); field(b, "top").value = round(w.t);
    field(b, "right").value = round(w.r); field(b, "bottom").value = round(w.b);
    draw();
  }
  function whole(b) { var w = read(b); return w.l <= 0 && w.t <= 0 && w.r >= 100 && w.b >= 100; }
  function onlyWhole() { return boxes.length === 1 && whole(boxes[0]); }

  function draw() {
    var g = shade.getContext("2d");
    g.clearRect(0, 0, 1000, 1000);
    if (boxes.length) { g.fillStyle = "rgba(0,0,0,0.5)"; g.fillRect(0, 0, 1000, 1000); }
    boxes.forEach(function (b, i) {
      var w = read(b), wide = Math.max(0, w.r - w.l), high = Math.max(0, w.b - w.t);
      b.el.style.left = w.l + "%";
      b.el.style.top = w.t + "%";
      b.el.style.width = wide + "%";
      b.el.style.height = high + "%";
      // The smaller box lies on top, so none is hidden under a larger one.
      b.el.style.zIndex = 20000 - Math.round(wide * high);
      b.el.firstChild.textContent = i + 1;
      b.el.setAttribute("aria-label", "Box " + (i + 1) + ". Arrows move it, Shift and arrows change its size, Delete removes it.");
      b.row.querySelector("legend").textContent = "Box " + (i + 1);
      b.row.querySelector(".wdel").textContent = "Delete box " + (i + 1);
      g.clearRect(w.l * 10, w.t * 10, wide * 10, high * 10);
    });
    add.disabled = boxes.length >= MAX && !onlyWhole();
    full.hidden = !add.disabled;
    empty.hidden = boxes.length > 0;
    none.value = boxes.length ? "" : "1";
  }

  function take(row) {
    var el = document.createElement("div");
    el.className = "wbox";
    el.tabIndex = 0;
    el.setAttribute("role", "group");
    el.appendChild(document.createElement("span"));
    // The corners come last, so that they win over the sides on a small box.
    ["n", "s", "w", "e", "nw", "ne", "sw", "se"].forEach(function (c) {
      var h = document.createElement("i");
      h.dataset.c = c;
      el.appendChild(h);
    });
    var b = { row: row, el: el };
    var del = row.querySelector(".wdel");
    del.hidden = false;
    del.addEventListener("click", function () { remove(b); add.focus(); });
    el.addEventListener("keydown", function (e) { key(b, e); });
    stage.appendChild(el);
    boxes.push(b);
    return b;
  }

  function remove(b) {
    b.el.remove();
    b.row.remove();
    boxes.splice(boxes.indexOf(b), 1);
    draw();
  }

  // A new box takes the place of one that is the whole picture, which cannot
  // have another beside it.
  function create(w) {
    if (onlyWhole()) remove(boxes[0]);
    if (boxes.length >= MAX) return null;
    var row = blank.content.firstElementChild.cloneNode(true);
    rows.appendChild(row);
    var b = take(row);
    write(b, w);
    return b;
  }

  function moved(was, dx, dy) {
    var wide = was.r - was.l, high = was.b - was.t;
    var l = Math.min(100 - wide, Math.max(0, was.l + dx)), t = Math.min(100 - high, Math.max(0, was.t + dy));
    return { l: l, t: t, r: l + wide, b: t + high };
  }

  function sized(was, c, dx, dy) {
    var w = { l: was.l, t: was.t, r: was.r, b: was.b };
    if (c.indexOf("w") >= 0) w.l = Math.max(0, Math.min(was.r - MIN, was.l + dx));
    if (c.indexOf("e") >= 0) w.r = Math.min(100, Math.max(was.l + MIN, was.r + dx));
    if (c.indexOf("n") >= 0) w.t = Math.max(0, Math.min(was.b - MIN, was.t + dy));
    if (c.indexOf("s") >= 0) w.b = Math.min(100, Math.max(was.t + MIN, was.b + dy));
    return w;
  }

  function key(b, e) {
    if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      remove(b);
      if (boxes.length) boxes[boxes.length - 1].el.focus(); else add.focus();
      return;
    }
    var by = { ArrowLeft: [-STEP, 0], ArrowRight: [STEP, 0], ArrowUp: [0, -STEP], ArrowDown: [0, STEP] }[e.key];
    if (!by || e.altKey || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    var c = by[0] ? "e" : "s";
    write(b, e.shiftKey ? sized(read(b), c, by[0], by[1]) : moved(read(b), by[0], by[1]));
  }

  function at(e) {
    var r = stage.getBoundingClientRect();
    return { x: Math.min(100, Math.max(0, (e.clientX - r.left) / r.width * 100)), y: Math.min(100, Math.max(0, (e.clientY - r.top) / r.height * 100)) };
  }

  // Takes the keyboard to a box without scrolling the picture away under a drag.
  function hold(b) { b.el.focus({ preventScroll: true }); }

  stage.addEventListener("pointerdown", function (e) {
    if (drag || e.button > 0) return;
    var el = e.target.closest(".wbox"), corner = e.target.dataset.c || "";
    var b = boxes.filter(function (x) { return x.el === el; })[0];
    // Where the press was, read before anything that could scroll the page.
    var from = at(e);
    // Dragging inside a box that is the whole picture draws a new one.
    if (b && !corner && whole(b)) { hold(b); b = null; }
    drag = { id: e.pointerId, b: b, corner: corner, from: from, was: b && read(b), drawing: !b };
    if (b) hold(b);
    stage.setPointerCapture(e.pointerId);
    e.preventDefault();
  });

  stage.addEventListener("pointermove", function (e) {
    if (!drag || e.pointerId !== drag.id) return;
    var p = at(e), from = drag.from, dx = p.x - from.x, dy = p.y - from.y;
    if (!drag.drawing) {
      write(drag.b, drag.corner ? sized(drag.was, drag.corner, dx, dy) : moved(drag.was, dx, dy));
      return;
    }
    var w = { l: Math.min(from.x, p.x), t: Math.min(from.y, p.y), r: Math.max(from.x, p.x), b: Math.max(from.y, p.y) };
    if (drag.b) { write(drag.b, w); return; }
    if (Math.abs(dx) < SLIP && Math.abs(dy) < SLIP) return; // a click, so far
    drag.b = create(w);
    if (!drag.b) full.hidden = false;
  });

  function end(e) {
    if (!drag || e.pointerId !== drag.id) return;
    if (drag.drawing && drag.b) {
      var w = read(drag.b);
      if (w.r - w.l < MIN) { w.l = Math.min(w.l, 100 - MIN); w.r = w.l + MIN; }
      if (w.b - w.t < MIN) { w.t = Math.min(w.t, 100 - MIN); w.b = w.t + MIN; }
      write(drag.b, w);
      hold(drag.b);
    }
    drag = null;
  }
  stage.addEventListener("pointerup", end);
  stage.addEventListener("pointercancel", end);
  rows.addEventListener("input", draw);

  // The first of these places that no box is at.
  add.addEventListener("click", function () {
    var places = [[35, 35], [5, 35], [65, 35], [35, 5], [35, 65]];
    var free = places.filter(function (p) {
      return !boxes.some(function (b) { var w = read(b); return Math.abs(w.l - p[0]) < 5 && Math.abs(w.t - p[1]) < 5; });
    })[0] || places[0];
    var b = create({ l: free[0], t: free[1], r: free[0] + 30, b: free[1] + 30 });
    if (b) hold(b);
  });

  Array.prototype.slice.call(rows.querySelectorAll(".wrow")).forEach(take);
  document.getElementById("wmore").hidden = false;
  draw();

  // The picture, with its own shape. Without one the numbers still work.
  var tries = 0;
  img.addEventListener("load", function () {
    stage.style.aspectRatio = img.naturalWidth + " / " + img.naturalHeight;
    stage.hidden = false;
    note.textContent = "Drag on the picture to draw a box. Drag a box to move it, or a corner or side to change its size. With a keyboard, Tab to a box and use the arrows.";
    draw();
  });
  img.addEventListener("error", function () {
    note.textContent = "No picture from the camera yet.";
    // A camera just added can take a while to give its first picture.
    if (++tries < 30) setTimeout(load, 2000);
  });
  function load() { img.src = form.dataset.still + "?t=" + Date.now(); }
  if (form.dataset.still) load();
})();
`
