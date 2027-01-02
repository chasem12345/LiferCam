package web

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lifercam/internal/about"
	"lifercam/internal/core"
	"lifercam/internal/live"
	"lifercam/internal/store"
)

const ingress = "/api/hassio_ingress/Zm9vLWJhcl90b2tlbg"

// crawlSetup has something on every Settings page.
type crawlSetup struct{ emptySetup }

func (crawlSetup) HasCamera() bool { return true }
func (crawlSetup) Overview() Overview {
	return Overview{Cameras: []CameraCard{{Name: "feeder", State: CameraConnected}}, Sound: SoundView{On: true}}
}
func (crawlSetup) Form(name, token string) (CameraForm, error) {
	f := CameraForm{Original: name, Name: name, Brand: "reolink", Token: token}
	if token != "" {
		f.Result = &TestResult{OK: true, Still: true, Streams: []StreamSeen{{Width: 640, Height: 360}}}
	}
	return f, nil
}
func (crawlSetup) Test(context.Context, CameraInput) string   { return "t1" }
func (crawlSetup) Save(CameraInput) (string, bool)            { return "t1", false }
func (crawlSetup) Still(string) ([]byte, bool)                { return []byte("jpeg"), true }
func (crawlSetup) Remove(string) error                        { return nil }
func (crawlSetup) SetPlace(string, string) error              { return nil }
func (crawlSetup) SetNaming(float64, float64) error           { return nil }
func (crawlSetup) SetKeeping(int, int) error                  { return nil }
func (crawlSetup) SetClips(bool, float64, int, *string) error { return nil }
func (crawlSetup) SetSound(bool) error                        { return nil }
func (crawlSetup) SetSoundModel(string) error                 { return nil }
func (crawlSetup) MicForm(string) (MicForm, error)            { return MicForm{Kind: MicNetwork}, nil }
func (crawlSetup) SaveMic(MicInput) error                     { return nil }
func (crawlSetup) RemoveMic(string) error                     { return nil }
func (crawlSetup) SetCameraListen(string, bool) error         { return nil }
func (crawlSetup) SetSpeciesInfo(bool) error                  { return nil }
func (crawlSetup) SetHomeAssistant(HomeAssistantInput) error  { return nil }
func (crawlSetup) TestAlert(context.Context) error            { return nil }
func (crawlSetup) CameraAreas(string) []core.Area             { return nil }
func (crawlSetup) SetAreas(string, []core.Area) error         { return nil }
func (crawlSetup) CameraWindows(string) []core.Window         { return nil }
func (crawlSetup) SetWindows(string, []core.Window) error     { return nil }
func (crawlSetup) CameraHasLarge(string) bool                 { return true }
func (crawlSetup) Unboxed() []string                          { return []string{"feeder"} }
func (crawlSetup) KeepWholePicture(string) error              { return nil }
func (crawlSetup) SetLocation(string, string) error           { return nil }
func (crawlSetup) SetLogLevel(string) error                   { return nil }
func (crawlSetup) Whereabouts() Whereabouts                   { return Whereabouts{Country: "US", State: "US-OK"} }
func (crawlSetup) TestHomeAssistant(context.Context, HomeAssistantInput) (string, string, error) {
	return "Connected.", "tok", nil
}

// crawlLive answers as a relay does: a playlist that names its files.
type crawlLive struct{ *fakeLive }

func (c crawlLive) Playlist(context.Context, string, bool) ([]byte, time.Duration, error) {
	return []byte("#EXTM3U\n#EXT-X-MAP:URI=\"init-a.mp4\"\n#EXTINF:1.0,\nsa-0.m4s\n"), time.Second, nil
}
func (c crawlLive) Open(_ string, _ bool, name string) (*os.File, error) {
	return os.Open(filepath.Join(c.dir, name))
}

// fullServer is a page with something of everything on it.
func fullServer(t *testing.T) (*Server, *fixture) {
	t.Helper()
	f := newFixture(t)
	f.record(t, f.r1, "jay", time.Minute)
	f.record(t, f.r2, "card", 4*time.Hour)
	// One species counts, so that the list and its file are there.
	if err := f.st.SetMark(f.r1, "v1", store.VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(t.TempDir(), "c.mp4")
	liveDir := t.TempDir()
	for _, p := range []string{clip, filepath.Join(liveDir, "init-a.mp4"), filepath.Join(liveDir, "sa-0.m4s")} {
		if err := os.WriteFile(p, []byte("0123456789"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.st.SaveClip(f.r1, "v1", clip); err != nil {
		t.Fatal(err)
	}
	aboutDir := t.TempDir()
	keepAbout(t, aboutDir, "card", about.Entry{INat: about.Photos{Source: about.Source{Checked: time.Now()},
		Photos: []about.Photo{{ID: 7, File: "photo-7.jpg", License: "cc-by", PageURL: "https://www.inaturalist.org/photos/7"}}}})
	lib := about.New(about.Options{Dir: aboutDir, Version: "1", Transport: &noNet{}})
	t.Cleanup(lib.Close)
	return &Server{Store: f.st, Names: names, ActiveRun: f.r2, CouldBeMin: 0.25, NameMin: 0.50, Loc: f.loc,
		Now: func() time.Time { return fixtureNow }, About: lib, Setup: crawlSetup{},
		Live: crawlLive{&fakeLive{dir: liveDir, cams: []live.Camera{{Name: "back yard", HasSharp: true}, {Name: "feeder"}}}}}, f
}

// proxyAt is the setting naming one trusted address.
func proxyAt(a string) func() netip.Addr {
	addr := netip.MustParseAddr(a)
	return func() netip.Addr { return addr }
}

// behindIngress serves the page the way Home Assistant does: under a prefix,
// which is taken off each request and named in a header, with the Host line
// the browser sent.
func behindIngress(t *testing.T, s *Server, prefix string) (front *httptest.Server) {
	t.Helper()
	s.ProxyFrom = proxyAt("127.0.0.1")
	back := httptest.NewServer(s.Handler())
	t.Cleanup(back.Close)
	target, err := url.Parse(back.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.Out.Header.Set("X-Ingress-Path", prefix)
		r.Out.Header.Set("X-Forwarded-Prefix", prefix)
	}}
	front = httptest.NewServer(http.StripPrefix(prefix, proxy))
	t.Cleanup(front.Close)
	return front
}

var (
	linkAttr   = regexp.MustCompile(`\s(href|src|action|formaction|poster|data-base|data-still|data-clean|data-raw)="([^"]*)"`)
	scriptPart = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	// A script or a style that writes an address of its own from the top would
	// leave the prefix out.
	ownAddress = regexp.MustCompile("[\"'`]/[A-Za-z]|url\\(\\s*[\"']?/")
	formPart   = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	inputPart  = regexp.MustCompile(`<(input|button)\b([^>]*)>`)
	selectPart = regexp.MustCompile(`(?s)<select\b([^>]*)>(.*?)</select>`)
	optionPart = regexp.MustCompile(`<option value="([^"]*)"( selected)?`)
	attrPart   = regexp.MustCompile(`([a-z-]+)(?:="([^"]*)")?`)
)

func attrs(s string) map[string]string {
	m := map[string]string{}
	for _, a := range attrPart.FindAllStringSubmatch(s, -1) {
		m[a[1]] = html.UnescapeString(a[2])
	}
	return m
}

type postForm struct {
	from, to *url.URL
	values   url.Values
}

type crawler struct {
	t      *testing.T
	origin *url.URL
	prefix string
	seen   map[string]bool
	queue  []*url.URL
	posts  map[string]postForm // one for each address a form posts to
}

// withoutPrefix takes out of a script the prefix written as it is (taplink.go):
// that is no address of the script's own.
func withoutPrefix(script, prefix string) string {
	if prefix == "" {
		return script
	}
	return strings.ReplaceAll(script, `"`+prefix+`"`, `""`)
}

// ref checks one address written on a page and queues it.
func (c *crawler) ref(from *url.URL, address string) *url.URL {
	c.t.Helper()
	if address == "" {
		c.t.Errorf("%s: an empty address", from)
		return nil
	}
	u, err := from.Parse(address)
	if err != nil {
		c.t.Errorf("%s: %q: %v", from, address, err)
		return nil
	}
	if u.Host != c.origin.Host {
		if u.Scheme != "https" {
			c.t.Errorf("%s leads away to %q", from, address)
		}
		return nil
	}
	if !strings.HasPrefix(u.Path, c.prefix+"/") {
		c.t.Errorf("%s: %q leads outside the prefix, to %s", from, address, u.Path)
		return nil
	}
	return u
}

func (c *crawler) add(u *url.URL) {
	if u == nil {
		return
	}
	// The arrows to the days before and after never end.
	for _, k := range []string{"day", "from"} {
		if d := u.Query().Get(k); d != "" && (d < "2026-12-22" || d > "2026-12-24") {
			return
		}
	}
	next := *u
	next.Fragment = ""
	if !c.seen[next.String()] {
		c.seen[next.String()] = true
		c.queue = append(c.queue, &next)
	}
}

// read looks through what one address answered.
func (c *crawler) read(at *url.URL, kind, body string) {
	c.t.Helper()
	switch {
	case strings.Contains(kind, "javascript"):
		if m := ownAddress.FindString(body); m != "" {
			c.t.Errorf("%s writes an address of its own: %s", at, m)
		}
	case strings.Contains(kind, "mpegurl"):
		for _, line := range strings.Split(body, "\n") {
			if _, uri, ok := strings.Cut(line, `URI="`); ok {
				c.add(c.ref(at, strings.TrimSuffix(uri, `"`)))
			} else if line != "" && line[0] != '#' {
				c.add(c.ref(at, line))
			}
		}
	case strings.Contains(kind, "text/html"):
		if strings.Contains(body, "could not be finished") {
			c.t.Errorf("%s was cut short", at)
		}
		for _, m := range scriptPart.FindAllStringSubmatch(body, -1) {
			if a := ownAddress.FindString(withoutPrefix(m[1], c.prefix)); a != "" {
				c.t.Errorf("%s: a script writes an address of its own: %s", at, a)
			}
		}
		if ownAddress.MatchString(regexp.MustCompile(`(?s)<style>.*?</style>`).FindString(body)) {
			c.t.Errorf("%s: a style writes an address of its own", at)
		}
		markup := scriptPart.ReplaceAllString(body, "")
		for _, m := range linkAttr.FindAllStringSubmatch(markup, -1) {
			attr, address := m[1], html.UnescapeString(m[2])
			if strings.HasPrefix(address, "#") || (attr == "data-still" && address == "") {
				continue
			}
			u := c.ref(at, address)
			if u == nil {
				continue
			}
			switch attr {
			case "action", "formaction": // the forms are read below
			case "data-base": // what the live player asks for
				for _, more := range []string{"small/index.m3u8", "sharp/index.m3u8", "still.jpg"} {
					c.add(c.ref(u, u.Path+more))
				}
			case "data-still": // what the area editor asks for
				c.add(c.ref(u, u.String()+"?t=1"))
			default:
				c.add(u)
			}
		}
		for _, f := range formPart.FindAllStringSubmatch(markup, -1) {
			c.form(at, attrs(f[1]), f[2])
		}
	}
}

// form notes a form: one that asks is followed, one that posts is kept to be
// sent after the reading, once for each address it goes to.
func (c *crawler) form(at *url.URL, form map[string]string, inside string) {
	c.t.Helper()
	values := url.Values{}
	targets := map[string]url.Values{} // by action, with the button that sends it
	action := form["action"]
	for _, m := range inputPart.FindAllStringSubmatch(inside, -1) {
		a := attrs(m[2])
		switch {
		case m[1] == "button" && a["type"] != "button":
			to := action
			if a["formaction"] != "" {
				to = a["formaction"]
			}
			if targets[to] == nil {
				targets[to] = url.Values{}
				if a["name"] != "" {
					targets[to].Set(a["name"], a["value"])
				}
			}
		case m[1] == "input" && a["type"] == "checkbox":
			if _, on := a["checked"]; on || a["name"] == "v" {
				values.Add(a["name"], a["value"])
			}
		case m[1] == "input" && a["name"] != "":
			values.Add(a["name"], a["value"])
		}
	}
	for _, m := range selectPart.FindAllStringSubmatch(inside, -1) {
		options := optionPart.FindAllStringSubmatch(m[2], -1)
		if len(options) == 0 {
			continue
		}
		chosen := options[0][1]
		for _, o := range options {
			if o[2] != "" {
				chosen = o[1]
			}
		}
		values.Set(attrs(m[1])["name"], html.UnescapeString(chosen))
	}
	for to, button := range targets {
		u := c.ref(at, to)
		if u == nil {
			continue
		}
		send := url.Values{}
		for k, v := range values {
			send[k] = v
		}
		for k, v := range button {
			send[k] = v
		}
		if form["method"] != "post" {
			get := *u
			get.RawQuery = send.Encode()
			c.add(&get)
		} else if _, had := c.posts[u.Path]; !had {
			c.posts[u.Path] = postForm{at, u, send}
		}
	}
}

func (c *crawler) drain() {
	c.t.Helper()
	for len(c.queue) > 0 {
		u := c.queue[0]
		c.queue = c.queue[1:]
		if len(c.seen) > 2000 {
			c.t.Fatal("the crawl does not end")
		}
		resp, err := noFollow.Get(u.String())
		if err != nil {
			c.t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			c.t.Errorf("%s: %d %s", u, resp.StatusCode, body)
			continue
		}
		c.read(u, resp.Header.Get("Content-Type"), string(body))
	}
}

// send posts each kept form, the ones that take something away last, and
// follows where each leads.
func (c *crawler) send() {
	c.t.Helper()
	sent := map[string]bool{}
	for {
		var paths []string
		for p := range c.posts {
			if !sent[p] {
				paths = append(paths, p)
			}
		}
		if len(paths) == 0 {
			return
		}
		last := func(p string) bool { return strings.Contains(p, "bulk") || strings.Contains(p, "remove") }
		slices.SortFunc(paths, func(a, b string) int {
			if last(a) != last(b) {
				if last(a) {
					return 1
				}
				return -1
			}
			return strings.Compare(a, b)
		})
		p := c.posts[paths[0]]
		sent[paths[0]] = true
		req, err := http.NewRequest("POST", p.to.String(), strings.NewReader(p.values.Encode()))
		if err != nil {
			c.t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", c.origin.Scheme+"://"+c.origin.Host)
		resp, err := noFollow.Do(req)
		if err != nil {
			c.t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusSeeOther:
			u := c.ref(p.to, resp.Header.Get("Location"))
			if u != nil {
				delete(c.seen, strings.Split(u.String(), "#")[0]) // it may say something new
				c.add(u)
			}
		case http.StatusOK, http.StatusBadRequest: // a page of its own
			c.read(p.to, resp.Header.Get("Content-Type"), string(body))
		default:
			c.t.Errorf("POST %s (from %s, %v): %d %s", p.to.Path, p.from, p.values, resp.StatusCode, body)
		}
		c.drain()
	}
}

// crawl reads every page that can be reached from the main ones, then sends
// every form, and returns what it asked for.
func crawl(t *testing.T, base, prefix string, f *fixture) (seen []string, posted []string) {
	t.Helper()
	origin, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	c := &crawler{t: t, origin: origin, prefix: prefix, seen: map[string]bool{}, posts: map[string]postForm{}}
	for _, p := range []string{"/", "/settings/camera?name=feeder", "/settings/camera?draft=t1", "/heard?day=2026-12-23", "/?day=2026-12-23&select=all", "/species?id=card"} {
		c.add(c.ref(origin, prefix+p))
	}
	c.drain()
	for u := range c.seen {
		seen = append(seen, strings.TrimPrefix(u, base+prefix))
	}
	c.send()
	for p := range c.posts {
		posted = append(posted, strings.TrimPrefix(p, prefix))
	}
	slices.Sort(posted)
	return seen, posted
}

func TestEveryAddressStaysUnderThePrefix(t *testing.T) {
	for _, prefix := range []string{"", ingress} {
		name := "with no proxy"
		if prefix != "" {
			name = "behind Home Assistant's ingress"
		}
		t.Run(name, func(t *testing.T) {
			s, f := fullServer(t)
			var base string
			if prefix == "" {
				srv := httptest.NewServer(s.Handler())
				t.Cleanup(srv.Close)
				base = srv.URL
			} else {
				base = behindIngress(t, s, prefix).URL
			}
			seen, posted := crawl(t, base, prefix, f)
			t.Logf("%d addresses, %d kinds of form posted", len(seen), len(posted))

			// The crawl is only worth something if it got everywhere.
			for _, start := range []string{"/", "/visit?", "/check", "/list", "/list?", "/species?", "/settings", "/settings/camera",
				"/summary", "/heard?", "/notices", "/loose", "/runs", "/live", "/?day=2026-12-22", "/?day=2026-12-24",
				"/kept", "/media/", "/about/photo?", "/list.csv", "/day.csv?", "/names.js?", "/scrub.js?", "/heard/sound?", "/settings/camera/still?",
				"/live/player.js", "/settings/areas.js", "/settings/window.js", "/live/back%20yard/small/index.m3u8", "/live/back%20yard/small/init-a.mp4",
				"/live/back%20yard/sharp/sa-0.m4s", "/live/back%20yard/still.jpg"} {
				if !slices.ContainsFunc(seen, func(u string) bool { return u == start || strings.HasPrefix(u, start) }) {
					t.Errorf("the crawl never reached %s", start)
				}
			}
			for _, p := range []string{"/check/yes", "/check/no", "/visit/mark", "/visit/keep", "/visits/bulk", "/heard/notbird", "/heard/never",
				"/settings/place", "/settings/naming", "/settings/keeping", "/settings/clips", "/settings/sound", "/settings/about", "/settings/where",
				"/settings/homeassistant", "/settings/homeassistant/test", "/settings/homeassistant/testalert",
				"/settings/camera/test", "/settings/camera/save", "/settings/camera/remove", "/settings/camera/areas",
				"/settings/camera/window"} {
				if !slices.Contains(posted, p) {
					t.Errorf("no form posted to %s", p)
				}
			}
		})
	}
}

// The scripts make addresses from what the page gave them; the crawl follows
// the same ones.
func TestTheScriptsBuildAddressesFromWhatThePageGaveThem(t *testing.T) {
	for _, part := range []string{`r.base + "index.m3u8"`, `r.base + list.map`, `r.base + s.name`, `card.dataset.base + "still.jpg"`} {
		if !strings.Contains(playerJS, part) {
			t.Errorf("the player no longer has %s", part)
		}
	}
	if !strings.Contains(areasJS, `form.dataset.still + "?t="`) {
		t.Error("the area editor asks for its picture another way")
	}
}

// Under a prefix a page is the same as without one, but for the prefix and the
// script that asks Home Assistant for the path (taplink.go).
func TestThePrefixIsTheOnlyDifference(t *testing.T) {
	s, f := fullServer(t)
	plain := httptest.NewServer(s.Handler())
	defer plain.Close()
	front := behindIngress(t, s, ingress) // the plain one is already made
	for _, p := range []string{"/", f.visitPage1, "/check", "/list", "/kept", "/species?id=card", "/settings", "/live", "/summary", "/heard?day=2026-12-23"} {
		_, a := get(t, plain, p)
		_, b := get(t, front, ingress+p)
		if a != strings.ReplaceAll(deepScript.ReplaceAllString(b, ""), ingress, "") || strings.Contains(a, "hassio") || !strings.Contains(b, ingress+"/check") {
			t.Errorf("%s differs by more than the prefix", p)
		}
	}
}

func TestOnlyTheProxysAddressIsBelieved(t *testing.T) {
	f := newFixture(t)
	s := &Server{Store: f.st, Names: names, Loc: f.loc, Hosts: []string{"birdbox.lan"}, ProxyFrom: proxyAt("192.168.1.5")}
	h := s.Handler()
	for _, c := range []struct {
		from, host string
		want       int
		prefixed   bool
	}{
		// The proxy: any name, and the prefix it names.
		{"192.168.1.5:40000", "homeassistant.local:8123", 200, true},
		{"[::ffff:192.168.1.5]:40000", "evil.example", 200, true},
		// Everyone else: the Host rule, and the header does nothing.
		{"192.168.1.20:40000", "192.168.1.9:8090", 200, false},
		{"192.168.1.20:40000", "birdbox.lan:8090", 200, false},
		{"127.0.0.1:40000", "localhost:8090", 200, false},
		{"192.168.1.20:40000", "homeassistant.local:8123", 421, false},
		{"192.168.1.6:40000", "evil.example", 421, false},
		{"nonsense", "evil.example", 421, false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr, r.Host = c.from, c.host
		r.Header.Set("X-Forwarded-Prefix", ingress)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := strings.Contains(w.Body.String(), ingress); w.Code != c.want || got != c.prefixed {
			t.Errorf("from %s to %s: %d (prefixed %v), want %d (prefixed %v)", c.from, c.host, w.Code, got, c.want, c.prefixed)
		}
	}
}

// The setting is asked on each request, so saving it needs no restart.
func TestTheProxysAddressCountsAtOnce(t *testing.T) {
	f := newFixture(t)
	var now netip.Addr
	h := (&Server{Store: f.st, Names: names, Loc: f.loc, ProxyFrom: func() netip.Addr { return now }}).Handler()
	ask := func() int {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = "homeassistant.local:8123" // httptest's RemoteAddr is 192.0.2.1
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	before := ask()
	now = netip.MustParseAddr("192.0.2.1")
	if after := ask(); before != 421 || after != 200 {
		t.Errorf("before %d, after %d", before, after)
	}
}

// From an address that is not the proxy's, the name it claims to pass on is not
// believed either.
func TestTheForwardedNameIsNotBelievedFromElsewhere(t *testing.T) {
	f := newFixture(t)
	h := (&Server{Store: f.st, Names: names, Loc: f.loc, ProxyFrom: proxyAt("192.168.1.5")}).Handler()
	form := url.Values{"run": {f.r1}, "id": {"v1"}, "keep": {"yes"}}
	r := httptest.NewRequest("POST", "/visit/keep", strings.NewReader(form.Encode()))
	r.Host = "192.168.1.9:8090"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://evil.example")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("%d", w.Code)
	}
}

func TestBehindTheProxyAnyNameWorksAndOtherSitesStillCannotPost(t *testing.T) {
	f := newFixture(t)
	s := &Server{Store: f.st, Names: names, Loc: f.loc, ProxyFrom: proxyAt("192.0.2.1")}
	h := s.Handler()
	post := func(origin, forwarded string) (int, string) {
		form := url.Values{"run": {f.r1}, "id": {"v1"}, "keep": {"yes"}, "next": {f.visitPage1}}
		r := httptest.NewRequest("POST", "/visit/keep", strings.NewReader(form.Encode()))
		r.Host = "homeassistant.local:8123" // httptest's RemoteAddr is 192.0.2.1
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Forwarded-Host", forwarded)
		r.Header.Set("X-Ingress-Path", ingress) // an older Home Assistant sends only this
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Header().Get("Location")
	}
	if code, to := post("http://homeassistant.local:8123", ""); code != 303 || to != ingress+f.visitPage1 {
		t.Errorf("by the Host line: %d %q", code, to)
	}
	if code, _ := post("https://abc.ui.nabu.casa", "abc.ui.nabu.casa"); code != 303 {
		t.Errorf("by the name the proxy passes on: %d", code)
	}
	if code, _ := post("http://evil.example", "homeassistant.local:8123"); code != 403 {
		t.Errorf("from another site: %d", code)
	}
}

func TestWithNoProxyThePrefixHeaderDoesNothing(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"X-Ingress-Path", "X-Forwarded-Prefix"} {
		req, _ := http.NewRequest("GET", f.srv.URL+"/", nil)
		req.Header.Set(name, "/elsewhere")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(body), "elsewhere") {
			t.Errorf("%s was believed", name)
		}
	}
}

func TestOnlyAPlainPathIsTakenAsAPrefix(t *testing.T) {
	for header, want := range map[string]string{
		ingress: ingress, ingress + "/": ingress, "/a": "/a",
		"": "", "/": "", "a/b": "", "//evil.example": "", "https://evil.example": "", "/a/../b": "", "/a/..": "",
		`/a"><script>`: "", "/a b": "", "/a?b": "", `/\evil`: "",
	} {
		h := http.Header{}
		h.Set("X-Ingress-Path", header)
		if got := prefixFrom(h); got != want {
			t.Errorf("%q: %q, want %q", header, got, want)
		}
	}
}
