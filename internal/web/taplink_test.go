package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"lifercam/internal/store"
)

// deepScript is the script of taplink.go as it stands in a page.
var deepScript = regexp.MustCompile(`(?s)<script>\n\(function\(\)\{\nif\(window\.parent===window\).*?</script>`)

func TestTheAlertsAddressOfAVisitGoesToItsPage(t *testing.T) {
	s, f := fullServer(t)
	plain := httptest.NewServer(s.Handler())
	t.Cleanup(plain.Close)
	front := behindIngress(t, s, ingress)
	for prefix, base := range map[string]string{"": plain.URL, ingress: front.URL + ingress} {
		resp, err := noFollow.Get(base + store.VisitPath(f.r1, "v1"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if to := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || to != prefix+f.visitPage1 {
			t.Errorf("under %q: %d %q", prefix, resp.StatusCode, to)
		}
	}
	if code, _ := get(t, plain, "/visit/"+f.r1+"/not*base64"); code != http.StatusNotFound {
		t.Errorf("a damaged address: %d", code)
	}
	if code, _ := get(t, plain, store.VisitPath(f.r1, "no such visit")); code != http.StatusNotFound {
		t.Errorf("a visit that is not there: %d", code)
	}
}

// A visit's id holds the camera's name; the path is safe whatever it is.
func TestAVisitsPathHoldsOnlySafeCharacters(t *testing.T) {
	id := "Back yard / ümlaut?#%-20261224T120000.000-card"
	path := store.VisitPath("20261224-120000-live", id)
	if !regexp.MustCompile(`^/visit/20261224-120000-live/[A-Za-z0-9_-]+$`).MatchString(path) {
		t.Fatal(path)
	}
	if got, ok := store.VisitID(path[strings.LastIndex(path, "/")+1:]); !ok || got != id {
		t.Errorf("%q %v", got, ok)
	}
}

func TestOnlyAPageBehindTheProxyAsksHomeAssistantForItsPath(t *testing.T) {
	s, f := fullServer(t)
	plain := httptest.NewServer(s.Handler())
	t.Cleanup(plain.Close)
	front := behindIngress(t, s, ingress)
	for _, p := range []string{"/", f.visitPage1, "/check", "/settings"} {
		if _, body := get(t, plain, p); strings.Contains(body, "subscribe-properties") {
			t.Errorf("%s asks with no proxy", p)
		}
		if _, body := get(t, front, ingress+p); len(deepScript.FindAllString(body, -1)) != 1 {
			t.Errorf("%s does not ask behind the proxy", p)
		}
	}
}

// The script is run by Node with stand-ins for the browser.
func TestTheScriptMovesOnlyFromTheRootPageAndOnlyToKnownPages(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not here to run the script")
	}
	s, _ := fullServer(t)
	resp, err := http.Get(behindIngress(t, s, ingress).URL + ingress + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	script := strings.TrimSuffix(strings.TrimPrefix(deepScript.FindString(string(body)), "<script>"), "</script>")
	run := `
const script = ` + "`" + `SCRIPT` + "`" + `;
const assert = require("assert");
const root = "` + ingress + `";
const store = new Map();
function load(paths, o = {}) {
  const went = [], asked = [], heard = [];
  const parent = { postMessage: (m) => asked.push(m.type) };
  const window = { parent };
  if (o.alone) window.parent = window;
  const location = { pathname: root + (o.at || "/"), search: o.search || "", replace: (u) => went.push(u) };
  const storage = o.noStorage
    ? { getItem() { throw new Error("no") }, setItem() { throw new Error("no") } }
    : { getItem: (k) => store.get(k) || null, setItem: (k, v) => store.set(k, v) };
  new Function("window", "location", "sessionStorage", "addEventListener", script)(
    window, location, storage, (t, f) => heard.push(f));
  for (const path of paths) {
    for (const f of heard) f({ source: o.stranger ? {} : parent,
      data: { type: "home-assistant/properties", route: { prefix: "/app/x", path } } });
  }
  return { went, asked };
}
const first = load(["/check"]);
assert.deepStrictEqual(first.asked, ["home-assistant/subscribe-properties"]);
assert.deepStrictEqual(first.went, [root + "/check"]);
assert.deepStrictEqual(load(["/check"]).went, [], "a second time");
assert.deepStrictEqual(load(["/visit/20261224-120000-live/YWI_-"]).went, [root + "/visit/20261224-120000-live/YWI_-"]);
// A later answer with another path is Home Assistant moving (an alert tapped
// while LiferCam was open): followed from any page, once.
store.clear();
assert.deepStrictEqual(load(["", "/heard"], { at: "/list" }).went, [root + "/heard"], "Home Assistant moved");
assert.deepStrictEqual(load(["/heard"]).went, [], "Today after that is not sent back");
assert.deepStrictEqual(load(["/list", "/list", "/list"], { at: "/list" }).went, [], "the same answer again");
assert.deepStrictEqual(load(["", "/nothere"], { at: "/list" }).went, [], "a later unknown page");
for (const path of ["", "/", "heard", "//evil.example", "/\\evil", "https://evil.example", "/list//x",
    "/visit/../../x", "/heard/.", "/nothere", "/listx", "/heard?a=1", "/check%2F", "/species/<b>", undefined]) {
  store.clear();
  assert.deepStrictEqual(load([path]).went, [], "path " + path);
}
store.clear();
assert.deepStrictEqual(load(["/heard"], { at: "/list" }).went, [], "not the root page");
assert.deepStrictEqual(load(["/heard"], { search: "?day=2026-12-23" }).went, [], "another day");
assert.deepStrictEqual(load(["/heard"], { stranger: true }).went, [], "not the parent");
assert.deepStrictEqual(load(["/heard"], { noStorage: true }).went, [], "no storage");
const alone = load(["/heard"], { alone: true });
assert.deepStrictEqual([alone.asked, alone.went], [[], []], "not in a frame");
`
	// The script is put in as it is, with what a template string would change escaped.
	safe := strings.NewReplacer(`\`, `\\`, "`", "\\`", "${", "\\${").Replace(script)
	file := filepath.Join(t.TempDir(), "deeplink.js")
	if err := os.WriteFile(file, []byte(strings.Replace(run, "SCRIPT", safe, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, file).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
