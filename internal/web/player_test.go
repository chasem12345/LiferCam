package web

import (
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The frame times read from the file are the ones ffprobe reads, also where
// the frames are unevenly apart, stored out of order, or the video waits for
// the sound.
func TestTheFrameTimesAreReadFromTheClip(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not here")
		}
	}
	for name, extra := range map[string][]string{
		"even":         {"-bf", "0"},
		"uneven":       {"-bf", "0", "-vf", "setpts=PTS+0.015*mod(N\\,3)/TB", "-fps_mode", "passthrough", "-video_track_timescale", "90000"},
		"out of order": {"-bf", "2"},
		"late":         {"-bf", "0", "-output_ts_offset", "0.5", "-avoid_negative_ts", "disabled"},
	} {
		path := filepath.Join(t.TempDir(), "c.mp4")
		args := append([]string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=25", "-t", "1",
			"-c:v", "libx264", "-pix_fmt", "yuv420p"}, extra...)
		if out, err := exec.Command("ffmpeg", append(args, "-movflags", "+faststart", path)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts_time", "-of", "csv=p=0", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		var probed []float64
		for _, line := range strings.Fields(string(out)) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(line, ","), 64)
			if err != nil {
				t.Fatal(err)
			}
			probed = append(probed, v)
		}
		slices.Sort(probed)
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		st, _ := file.Stat()
		got := mp4FrameTimes(file, st.Size())
		if len(got) != len(probed) {
			t.Fatalf("%s: %d frames, ffprobe %d", name, len(got), len(probed))
		}
		for i := range got {
			if math.Abs(got[i]-probed[i]) > 0.002 {
				t.Errorf("%s: frame %d at %.4f, ffprobe %.4f", name, i, got[i], probed[i])
				break
			}
		}
	}
}

func TestADamagedFileHasNoFrameTimes(t *testing.T) {
	for _, data := range []string{"", "0123456789", "\x00\x00\x00\x08moov", "\x7f\xff\xff\xffmoov0000", "\x00\x00\x00\x01moov\xff\xff\xff\xff\xff\xff\xff\xff"} {
		if got := mp4FrameTimes(strings.NewReader(data), int64(len(data))); got != nil {
			t.Errorf("%q: %v", data, got)
		}
	}
}

var playerScript = regexp.MustCompile(`(?s)<script>\n\(function\(\)\{\nvar v=document.getElementById\("clip"\).*?</script>`)

// The script is run by Node with stand-ins for the browser.
func TestThePlayerSeeksStepsAndSavesThePicture(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(t.TempDir(), "c.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SaveClip(f.r1, "v1", src); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	_, body := get(t, f.srv, "/visit?"+q)
	want(t, "player", body, `data-name="northern-cardinal-20261223-100000"`, `data-frames="/visit/frames?id=v1&amp;run=`,
		`id="seek" hidden`, "Back 1 s", "Back 1 frame", "Forward 1 frame", "Forward 1 s", "Save this picture")
	if code, times := get(t, f.srv, "/visit/frames?"+q); code != 200 || strings.TrimSpace(times) != "[]" {
		t.Errorf("times of a file that says none: %d %q", code, times)
	}
	if code, _ := get(t, f.srv, "/visit/frames?run="+f.r1+"&id=v2"); code != 404 {
		t.Errorf("a visit with no clip: %d", code)
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not here to run the script")
	}
	script := strings.TrimSuffix(strings.TrimPrefix(playerScript.FindString(body), "<script>"), "</script>")
	if script == "" {
		t.Fatal("no script")
	}
	run := `
const assert = require("assert");
function el(attrs) {
  const on = {};
  return { on, hidden: true, getAttribute: (n) => attrs[n], addEventListener: (t, f) => { (on[t] = on[t] || []).push(f) },
    fire(t, e) { const l = on[t] || []; if (t === "loadeddata") on[t] = []; l.forEach((f) => f(e)) } };
}
const saved = [], drawn = [];
const v = el({ "data-frames": "the-times", "data-name": "northern-cardinal-20261223-100000" });
Object.assign(v, { readyState: 0, networkState: 0, currentTime: 0, duration: 10, videoWidth: 3840, videoHeight: 2160,
  clientWidth: 400, loads: 0, load() { this.loads++ }, pause() { this.paused = true } });
const buttons = [-1, 1].map((n) => el({ "data-sec": String(n) }));
const steps = [-1, 1].map((n) => el({ "data-frame": String(n) }));
const bar = el({}), still = el({}), fail = el({});
bar.querySelectorAll = (s) => s.includes("data-sec") ? buttons : steps;
const byId = { clip: v, clipfail: fail, seek: bar, still };
const document = el({});
document.getElementById = (id) => byId[id];
document.body = { appendChild() {}, removeChild() {} };
document.createElement = (tag) => tag === "canvas"
  ? { getContext: () => ({ drawImage: (...a) => drawn.push(a.slice(1)) }), toBlob(f, type) { assert.strictEqual(type, "image/png"); f({ w: this.width, h: this.height }) } }
  : { click() { saved.push(this.download) } };
const URL = { createObjectURL: () => "blob:x", revokeObjectURL() {} };
const window = { fetch: true };
let fetched = 0;
const fetch = async (a) => { assert.strictEqual(a, "the-times"); fetched++; return { json: async () => [0, 0.04, 0.041, 0.2, 0.24] } };
new Function("window", "document", "URL", "fetch", "setTimeout", SCRIPT)(window, document, URL, fetch, () => {});
const tick = () => new Promise((r) => setImmediate(r));
const near = (a, b) => assert(Math.abs(a - b) < 1e-9, a + " is not " + b);
const key = (k, target = "BODY") => { let stopped = false;
  document.fire("keydown", { key: k, target: { tagName: target }, preventDefault() { stopped = true }, stopPropagation() {} }); return stopped };
(async () => {
  assert.strictEqual(bar.hidden, false, "the buttons show");
  // Nothing is fetched until wanted; then the press is carried out.
  assert.strictEqual(v.loads, 0);
  buttons[1].fire("click");
  assert.strictEqual(v.loads, 1); assert.strictEqual(v.currentTime, 0);
  v.readyState = 4; v.fire("loadeddata");
  near(v.currentTime, 1);
  buttons[0].fire("click"); near(v.currentTime, 0);
  buttons[0].fire("click"); near(v.currentTime, 0);
  v.currentTime = 9.5; buttons[1].fire("click"); near(v.currentTime, 10);
  // A frame at a time, by the times of the clip's own frames.
  v.currentTime = 0;
  // The frames at 0.04 and 0.041 are a burst: one step. Each step asks for the
  // frame near its end.
  for (const t of [0.1995, 0.2395, 0.241, 0.241]) { v.paused = false; steps[1].fire("click"); await tick(); await tick(); near(v.currentTime, t); assert(v.paused) }
  for (const t of [0.2395, 0.1995, 0.0395, 0.0395]) { steps[0].fire("click"); await tick(); near(v.currentTime, t) }
  assert.strictEqual(fetched, 1);
  // Keys, but not while typing.
  v.currentTime = 2; assert(key("ArrowRight")); near(v.currentTime, 3);
  assert(key("ArrowLeft")); near(v.currentTime, 2);
  assert(!key("ArrowLeft", "INPUT")); near(v.currentTime, 2);
  assert(!key("x"));
  v.currentTime = 0; assert(key(".")); await tick(); near(v.currentTime, 0.1995);
  assert(key(",")); await tick(); near(v.currentTime, 0.0395);
  // The picture is the video's own size, not the drawn one.
  v.currentTime = 4.2; still.fire("click");
  assert.deepStrictEqual(drawn, [[0, 0, 3840, 2160]]);
  assert.deepStrictEqual(saved, ["northern-cardinal-20261223-100000-4.20s.png"]);
  // A browser that cannot play the clip: the buttons do nothing.
  v.readyState = 0; v.videoWidth = 0; v.currentTime = 0;
  buttons[1].fire("click"); steps[1].fire("click"); still.fire("click");
  assert.strictEqual(v.currentTime, 0); assert.strictEqual(saved.length, 1);
})().catch((e) => { console.error(e); process.exit(1) });
`
	file := filepath.Join(t.TempDir(), "player.js")
	if err := os.WriteFile(file, []byte(strings.Replace(run, "SCRIPT", strconv.Quote(script), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, file).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
