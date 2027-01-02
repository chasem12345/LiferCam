package web

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Both pages that play a clip offer the full-screen player, hidden until its
// script runs, and the visit page's own player needs no script.
func TestThePagesWithClipsOfferTheScrubPlayer(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(t.TempDir(), "c.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SaveClip(f.r1, "v1", src); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetKept(f.r1, "v1", true); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	button := []string{`scrub-open" data-clip="/media/`, `data-name="northern-cardinal-20261223-100000"`,
		`data-frames="/visit/frames?id=v1&amp;run=`, `hidden>Scrub / still</button>`, `<script src="/scrub.js?v=` + scrubVersion + `" defer></script>`}
	_, body := get(t, f.srv, "/visit?"+q)
	want(t, "visit", body, append(button, `<video id="clip" class="hero" controls`, "Save the clip")...)
	_, body = get(t, f.srv, "/kept")
	want(t, "kept", body, append(button, "&#9654; Play")...)
	if code, times := get(t, f.srv, "/visit/frames?"+q); code != 200 || strings.TrimSpace(times) != "[]" {
		t.Errorf("times of a file that says none: %d %q", code, times)
	}
	if code, _ := get(t, f.srv, "/visit/frames?run="+f.r1+"&id=v2"); code != 404 {
		t.Errorf("a visit with no clip: %d", code)
	}
	for path, kept := range map[string]string{"/scrub.js?v=" + scrubVersion: "private, max-age=31536000, immutable", "/scrub.js": "no-cache"} {
		resp, err := http.Get(f.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); resp.StatusCode != 200 || got != kept {
			t.Errorf("%s: %d %q", path, resp.StatusCode, got)
		}
	}
}

// scrubPage is a stand-in for the browser, with one clip's button on the page.
const scrubPage = `
const assert = require("assert");
const drawn = [], saved = [], revoked = [], seeks = [];
function El(tag) {
  const e = { tagName: tag.toUpperCase(), children: [], attrs: {}, on: {}, style: {}, className: "", hidden: false, disabled: false,
    parentNode: null, inert: false, _text: "",
    appendChild(c) { c.parentNode = e; e.children.push(c); return c },
    removeChild(c) { e.children.splice(e.children.indexOf(c), 1); c.parentNode = null; return c },
    setAttribute(k, v) { e.attrs[k] = String(v) }, getAttribute(k) { return k in e.attrs ? e.attrs[k] : null },
    removeAttribute(k) { delete e.attrs[k]; if (k === "src") e.src = "" },
    addEventListener(t, f, o) { (e.on[t] = e.on[t] || []).push({ f, once: o && o.once }) },
    fire(t, ev) { ev = Object.assign({ type: t, target: e, prevented: false, preventDefault() { this.prevented = true }, stopPropagation() {} }, ev);
      const l = (e.on[t] || []).slice(); e.on[t] = (e.on[t] || []).filter((x) => !x.once); l.forEach((x) => x.f(ev)); return ev },
    focus() {}, setPointerCapture() {},
    click() { if (e.tagName === "A" && e.download !== undefined) saved.push(e.download); else e.fire("click") } };
  Object.defineProperty(e, "textContent", { get: () => e._text, set: (v) => { e._text = v; e.children = [] } });
  if (tag === "div") e.getBoundingClientRect = () => ({ left: 0, top: 100, width: 400, height: 600 });
  if (tag === "video") {
    let now = 0;
    Object.assign(e, { src: "", videoWidth: 3840, videoHeight: 2160, duration: 10, paused: true, seeking: false, playbackRate: 1,
      play() { e.paused = false; e.fire("play") }, pause() { e.paused = true; e.fire("pause") }, load() {} });
    Object.defineProperty(e, "currentTime", { get: () => now, set: (v) => { now = v; seeks.push(v) } });
  }
  if (tag === "canvas") {
    e.getContext = () => ({ drawImage: (...a) => drawn.push(a.slice(1)) });
    e.toBlob = (f, type) => { assert.strictEqual(type, "image/png"); f({}) };
  }
  return e;
}
const body = El("body"), head = El("head"), nav = El("nav"), opener = El("button");
body.appendChild(nav);
Object.assign(opener.attrs, { "data-clip": "/p/media/c.mp4", "data-frames": "/p/frames", "data-name": "northern-cardinal-20261223-100000", "data-title": "Northern Cardinal" });
opener.hidden = true;
const inline = El("video"); inline.paused = false;
const document = El("document");
Object.assign(document, { head, body, createElement: El,
  querySelectorAll: (s) => s === ".scrub-open" ? [opener] : s === "video" ? [inline] : [] });
const window = El("window");
window.AbortController = AbortController;
const history = { state: null, entries: 0, pushState(s) { this.entries++; this.state = s },
  under: [], back() { this.entries--; this.state = this.under.pop() || null; window.fire("popstate") } };
const URL = { createObjectURL: () => "blob:clip", revokeObjectURL: (u) => revoked.push(u) };
let clip = () => reply([[1, 2], [3, 4]], "4"), fetched = [];
function reply(parts, length, ok = true) {
  let i = 0;
  return { ok, status: ok ? 200 : 500, headers: { get: () => length },
    body: { getReader: () => ({ read: async () => i < parts.length ? { done: false, value: new Uint8Array(parts[i++]) } : { done: true } }) } };
}
const fetch = async (u) => { fetched.push(u); if (u === "/p/frames") return { json: async () => [0, 0.04, 0.041, 0.2, 0.24] }; return clip() };
new Function("window", "document", "history", "URL", "fetch", "Blob", "setTimeout", SCRIPT)(window, document, history, URL, fetch, Blob, () => {});
const S = window.lifercamScrub;
const tick = () => new Promise((r) => setTimeout(r, 5));
const near = (a, b, why) => assert(Math.abs(a - b) < 1e-6, (why || "") + " " + a + " is not " + b);
function all(e, f, out = []) { if (f(e)) out.push(e); e.children.forEach((c) => all(c, f, out)); return out }
const overlay = () => body.children.find((c) => c.className === "sc");
const find = (f) => all(overlay(), f)[0];
const btn = (t) => find((e) => e.tagName === "BUTTON" && e._text === t);
const cls = (c) => find((e) => e.className === c);
const video = () => find((e) => e.tagName === "VIDEO");
const key = (k, type = "keydown") => document.fire(type, { key: k }).prevented;
async function opened() {
  opener.fire("click"); await tick();
  const v = video(); v.fire("loadedmetadata"); v.fire("loadeddata"); return v;
}
`

// runScrub runs the player's script under Node with the stand-ins, then test.
func runScrub(t *testing.T, test string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not here to run the script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "scrub.js")
	if err := os.WriteFile(script, []byte(scrubScript), 0o600); err != nil {
		t.Fatal(err)
	}
	page := `const SCRIPT = require("fs").readFileSync(__dirname + "/scrub.js", "utf8");` + scrubPage +
		"(async () => {\n" + test + "\n})().catch((e) => { console.error(e); process.exit(1) });\n"
	file := filepath.Join(dir, "test.js")
	if err := os.WriteFile(file, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, file).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

// The stage is 400 by 600 and the picture 16:9, so it lies 400 by 225 with
// 187.5 above and below.
func TestTheZoomStaysInTheStage(t *testing.T) {
	runScrub(t, `
const b = S.box(400, 600, 3840, 2160);
assert.deepStrictEqual(b, { W: 400, H: 600, ox: 0, oy: 187.5, pw: 400, ph: 225 });
assert.deepStrictEqual(S.limit(b, { s: 0.3, x: 50, y: 50 }), { s: 1, x: 0, y: 0 });
assert.strictEqual(S.limit(b, { s: 20, x: 0, y: 0 }).s, 8);
// Clamped: the picture's edges do not come inside the stage; while it is
// shorter than the stage it stays in the middle.
let z = S.limit(b, { s: 2, x: 500, y: 500 });
assert.deepStrictEqual(z, { s: 2, x: 0, y: -300 });
z = S.limit(b, { s: 2, x: -5000, y: 0 });
assert.deepStrictEqual(z, { s: 2, x: -400, y: -300 });
z = S.limit(b, { s: 4, x: 0, y: 5000 });
near(z.y + 4 * 187.5, 0, "top edge");
z = S.limit(b, { s: 4, x: 0, y: -5000 });
near(z.y + 4 * 412.5, 600, "bottom edge");
// A pinch keeps what was between the fingers between them, also as they move.
const start = { s: 4, x: -600, y: -900 }, m0 = { x: 150, y: 320 };
for (const [m, d] of [[m0, 150], [{ x: 180, y: 300 }, 130]]) {
  z = S.pinch(b, start, m0, 100, m, d);
  near(z.s, 4 * d / 100);
  near((m.x - z.x) / z.s, (m0.x - start.x) / start.s, "across");
  near((m.y - z.y) / z.s, (m0.y - start.y) / start.s, "down");
}
assert.deepStrictEqual(S.pinch(b, start, m0, 100, m0, 1), { s: 1, x: 0, y: 0 });
// A double tap: 3x at the point, and back.
z = S.doubleTap(b, { s: 1, x: 0, y: 0 }, { x: 100, y: 300 });
near(z.s, 3); near((100 - z.x) / 3, 100); near((300 - z.y) / 3, 300);
assert.deepStrictEqual(S.doubleTap(b, z, { x: 10, y: 10 }), { s: 1, x: 0, y: 0 });
assert.strictEqual(S.zoomAt(b, z, { x: 0, y: 0 }, 99).s, 8);
`)
}

func TestTheZoomedPictureIsTheVisiblePartAtTheVideosSize(t *testing.T) {
	runScrub(t, `
const b = S.box(400, 600, 3840, 2160);
const whole = { x: 0, y: 0, w: 3840, h: 2160 };
assert.deepStrictEqual(S.crop(b, { s: 1, x: 0, y: 0 }, 3840, 2160), whole);
// At 2x the picture is 800 by 450: half its width shows, all its height.
assert.deepStrictEqual(S.crop(b, { s: 2, x: -400, y: -300 }, 3840, 2160), { x: 1920, y: 0, w: 1920, h: 2160 });
// At 4x, the top left corner: 100 of 400 across, 150 of 225 down.
assert.deepStrictEqual(S.crop(b, { s: 4, x: 0, y: -750 }, 3840, 2160), { x: 0, y: 0, w: 960, h: 1440 });
assert.deepStrictEqual(S.crop(b, S.limit(b, { s: 8, x: -99999, y: -99999 }), 3840, 2160), { x: 3360, y: 1440, w: 480, h: 720 });
// A tall picture in the same stage.
assert.deepStrictEqual(S.crop(S.box(400, 600, 1000, 2000), { s: 2, x: -200, y: -300 }, 1000, 2000), { x: 167, y: 500, w: 666, h: 1000 });
`)
}

func TestTheClipIsDownloadedThenPlayed(t *testing.T) {
	runScrub(t, `
assert.strictEqual(opener.hidden, false, "the button shows");
assert.strictEqual(fetched.length, 0, "nothing is fetched until asked");
// Progress, by the length the server says, or in bytes.
let said = [];
const blob = await S.load("/p/media/c.mp4", undefined, (g, n) => said.push(S.progressText(g, n)));
assert.strictEqual(blob.size, 4);
assert.deepStrictEqual(said, ["Loading the clip, 50%", "Loading the clip, 100%"]);
assert.strictEqual(S.progressText(12e6, 0), "Loading the clip, 12 MB");
clip = () => reply([[1]], "4");
await assert.rejects(S.load("/c", undefined, () => {}), /cut short/);
clip = () => reply([], "0", false);
await assert.rejects(S.load("/c", undefined, () => {}), /500/);

// Played from memory.
let let_go;
clip = () => new Promise((r) => { let_go = () => r(reply([[1, 2]], "2")) });
opener.fire("click");
assert.strictEqual(cls("sc-msg")._text, "Loading the clip");
assert(btn("Play").disabled); assert(inline.paused, "the page's own player stops");
assert(nav.inert);
let_go(); await tick();
const v = video();
assert.strictEqual(v.src, "blob:clip");
v.fire("loadedmetadata"); v.fire("loadeddata");
assert(!v.paused); assert(!btn("Pause").disabled); assert(cls("sc-msg").hidden);
btn("1/4x").fire("click");
assert.strictEqual(v.playbackRate, 0.25);
assert.strictEqual(btn("1/4x").attrs["aria-pressed"], "true");
assert.strictEqual(btn("1x").attrs["aria-pressed"], "false");
btn("Close").fire("click");
assert(!overlay()); assert(!nav.inert); assert.deepStrictEqual(revoked, ["blob:clip"]);

// A failed download plays the file's own address and says so.
clip = () => { throw new Error("no network") };
const w = await opened();
assert.strictEqual(w.src, "/p/media/c.mp4");
assert.strictEqual(cls("sc-note")._text, "Could not download the clip first. Seeking may be slower.");
assert(!btn("Pause").disabled);
w.fire("error");
assert.strictEqual(cls("sc-msg")._text, "This clip could not be loaded or played here.");
btn("Close").fire("click");

// A device that cannot decode the video says so and offers the file.
clip = () => reply([[1]], "1");
opener.fire("click"); await tick();
video().videoWidth = 0; video().fire("loadedmetadata");
assert.strictEqual(cls("sc-msg")._text, "This device cannot play the camera's video (HEVC).");
const link = find((e) => e.tagName === "A");
assert.strictEqual(link.href, "/p/media/c.mp4"); assert.strictEqual(link.attrs.download, "");
assert(btn("Play").disabled);
`)
}

func TestTheBackButtonClosesThePlayer(t *testing.T) {
	runScrub(t, `
await opened();
assert.strictEqual(history.entries, 1);
opener.fire("click");
assert.strictEqual(history.entries, 1, "opened twice");
// The phone's back button: the browser drops the entry and says so.
history.back();
assert(!overlay());
// A page reloaded with the player open stands on an old entry of its own.
history.under.push({ lifercamScrub: 1 }); history.entries = 0;
await opened();
history.back();
assert(!overlay()); assert.strictEqual(history.entries, 0); assert(!nav.inert);
// Close and Escape take the entry off themselves.
for (const close of [() => btn("Close").fire("click"), () => assert(key("Escape"))]) {
  await opened();
  assert.strictEqual(history.entries, 1);
  close();
  assert(!overlay()); assert.strictEqual(history.entries, 0);
}
// Closed before the download ended: nothing is left over.
let let_go;
clip = () => new Promise((r) => { let_go = () => r(reply([[1]], "1")) });
opener.fire("click"); history.back(); let_go(); await tick();
assert(!overlay()); assert.strictEqual(revoked.length, 4);
assert(!key("ArrowLeft"), "keys are the page's own again");
`)
}

func TestTheScrubPlayerStepsZoomsAndSaves(t *testing.T) {
	runScrub(t, `
const v = await opened();
await tick();
// Seconds, kept inside the clip.
v.currentTime = 9.5; btn("Forward 1 s").fire("click"); near(v.currentTime, 10);
v.currentTime = 0.5; btn("Back 1 s").fire("click"); near(v.currentTime, 0);
// A frame at a time, by the times of the clip's own frames. The frames at 0.04
// and 0.041 are a burst: one step. Each step asks for the frame near its end.
for (const t of [0.1995, 0.2395, 0.241, 0.241]) { v.paused = false; btn("Forward 1 frame").fire("click"); near(v.currentTime, t); assert(v.paused) }
for (const t of [0.2395, 0.1995, 0.0395, 0.0395]) { btn("Back 1 frame").fire("click"); near(v.currentTime, t) }
near(S.stepTarget([], 1, 1), 1.04);
// Keys.
v.currentTime = 2; assert(key("ArrowRight")); near(v.currentTime, 3);
assert(key("ArrowLeft")); near(v.currentTime, 2);
v.currentTime = 0; assert(key(".")); near(v.currentTime, 0.1995);
assert(key(",")); near(v.currentTime, 0.0395);
assert(key(" ")); assert(!v.paused); assert(key(" ", "keyup")); assert(!v.paused);
assert(key(" ")); assert(v.paused);
assert(!key("x"));
// The scrubber: one seek at a time while it is dragged.
const bar = find((e) => e.tagName === "INPUT");
assert.strictEqual(bar.max, 10);
seeks.length = 0;
bar.value = "3"; bar.fire("input"); v.seeking = true;
bar.value = "4"; bar.fire("input"); bar.value = "5"; bar.fire("input");
assert.deepStrictEqual(seeks, [3]);
v.seeking = false; v.fire("seeked");
assert.deepStrictEqual(seeks, [3, 5]);
bar.fire("change");

// The whole picture is the video's own size.
v.currentTime = 4.2; btn("Save this picture").fire("click");
assert.deepStrictEqual(drawn.pop(), [0, 0, 3840, 2160, 0, 0, 3840, 2160]);
assert.strictEqual(saved.pop(), "northern-cardinal-20261223-100000-4.20s.png");

// Two fingers, then one. The stage begins 100 down the page.
const stage = cls("sc-stage"), reset = cls("sc-reset"), zsave = btn("Save the zoomed part");
const at = (type, id, x, y, time = 0) => stage.fire(type, { pointerId: id, clientX: x, clientY: y + 100, timeStamp: time, pointerType: "touch", button: 0 });
const now = () => { const m = /translate\((.*)px,(.*)px\) scale\((.*)\)/.exec(v.style.transform); return m ? { x: +m[1], y: +m[2], s: +m[3] } : { x: 0, y: 0, s: 1 } };
assert(reset.hidden); assert.strictEqual(zsave.className, "sc-off");
at("pointerdown", 1, 150, 300); at("pointerdown", 2, 250, 300);
at("pointermove", 1, 100, 300); at("pointermove", 2, 300, 300);
near(now().s, 2); near((200 - now().x) / 2, 200, "the point between the fingers");
assert(!reset.hidden); assert.strictEqual(zsave.className, "");
at("pointerup", 2, 300, 300);
at("pointermove", 1, 1000, 900);
assert.deepStrictEqual(now(), { x: 0, y: -300, s: 2 }, "panned to the edge");
at("pointercancel", 1, 1000, 900);
// Stepping and playing keep the zoom.
btn("Forward 1 frame").fire("click"); near(now().s, 2);
zsave.fire("click");
assert.deepStrictEqual(drawn.pop(), [0, 0, 1920, 2160, 0, 0, 1920, 2160]);
assert(saved.pop().endsWith("s-zoomed.png"));
reset.fire("click");
assert.strictEqual(v.style.transform, ""); assert(reset.hidden);

// The wheel.
assert(stage.fire("wheel", { deltaY: -200, deltaMode: 0, clientX: 200, clientY: 400 }).prevented);
near(now().s, Math.exp(0.4));
stage.fire("wheel", { deltaY: 5000, deltaMode: 0, clientX: 200, clientY: 400 });
assert.strictEqual(v.style.transform, "");

// Double tap: 3x there, and back. Two slow taps are no double tap.
const tap = (x, y, time) => { at("pointerdown", 7, x, y, time); at("pointerup", 7, x, y, time + 50) };
tap(100, 300, 1000); tap(102, 301, 2000); assert.strictEqual(v.style.transform, "");
tap(100, 300, 2200); near(now().s, 3); near((100 - now().x) / 3, 100, "the tapped point");
tap(100, 300, 3000); tap(100, 300, 3200); assert.strictEqual(v.style.transform, "");
`)
}
