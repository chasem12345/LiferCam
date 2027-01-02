package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lifercam/internal/live"
)

type fakeLive struct {
	cams     []live.Camera
	dir      string
	starting bool
	asked    []string
}

func (f *fakeLive) has(camera string) bool {
	for _, c := range f.cams {
		if c.Name == camera {
			return true
		}
	}
	return false
}
func (f *fakeLive) Cameras() []live.Camera { return f.cams }
func (f *fakeLive) State(string) string    { return "watching" }
func (f *fakeLive) Playlist(_ context.Context, camera string, sharp bool) ([]byte, time.Duration, error) {
	if !f.has(camera) {
		return nil, 0, live.ErrNoCamera
	}
	f.asked = append(f.asked, camera)
	if f.starting {
		return nil, 0, live.ErrStarting
	}
	return []byte("#EXTM3U\n"), 1500 * time.Millisecond, nil
}
func (f *fakeLive) Open(camera string, sharp bool, name string) (*os.File, error) {
	if !f.has(camera) || name != "s1-0.m4s" {
		return nil, live.ErrNoFile
	}
	return os.Open(filepath.Join(f.dir, name))
}
func (f *fakeLive) Still(_ context.Context, camera string) ([]byte, bool, error) {
	if !f.has(camera) {
		return nil, false, live.ErrNoCamera
	}
	if f.starting {
		return nil, false, nil
	}
	return []byte("jpeg"), true, nil
}

func liveServer(t *testing.T, l Live) *httptest.Server {
	t.Helper()
	f := newFixture(t)
	s := &Server{Store: f.st, Names: names, Loc: f.loc, Live: l}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestTheLivePageHasAPlayerForEachCamera(t *testing.T) {
	for _, c := range []struct {
		live       Live
		want       []string
		players    int
		sharpBoxes int
	}{
		{nil, []string{"not watching any camera"}, 0, 0},
		{&fakeLive{}, []string{"No camera yet", `href="/settings"`}, 0, 0},
		{&fakeLive{cams: []live.Camera{{Name: "feeder", State: "watching", HasSharp: true}}},
			[]string{"feeder", "watching", "Sound on", `data-base="/live/feeder/"`, `src="/live/player.js"`}, 1, 1},
		{&fakeLive{cams: []live.Camera{{Name: "feeder", HasSharp: true}, {Name: "back yard", State: "no picture"}}},
			[]string{"back yard", "no picture", `data-base="/live/back%20yard/"`}, 2, 1},
	} {
		code, body := get(t, liveServer(t, c.live), "/live")
		if code != http.StatusOK {
			t.Fatalf("%d", code)
		}
		for _, want := range c.want {
			if !strings.Contains(body, want) {
				t.Errorf("the page lacks %q", want)
			}
		}
		if n := strings.Count(body, "<video"); n != c.players {
			t.Errorf("%d players, want %d", n, c.players)
		}
		if n := strings.Count(body, `class="live-sharp"`); n != c.sharpBoxes {
			t.Errorf("%d Sharp boxes, want %d", n, c.sharpBoxes)
		}
		if !strings.Contains(body, `<a href="/live" class="on" aria-current="page">`) {
			t.Error("the navigation does not mark Live")
		}
	}
}

func TestTheLiveRoutesServeTheRelaysFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "s1-0.m4s"), []byte("segment"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeLive{dir: dir, cams: []live.Camera{{Name: "back yard"}}}
	srv := liveServer(t, f)
	ask := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}
	r, body := ask("/live/back%20yard/small/index.m3u8")
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" ||
		r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Live-Age") != "1.50" ||
		r.Header.Get("X-Live-State") != "watching" || body != "#EXTM3U\n" {
		t.Errorf("playlist: %d %v %q", r.StatusCode, r.Header, body)
	}
	if r, body := ask("/live/back%20yard/small/s1-0.m4s"); r.StatusCode != 200 || r.Header.Get("Content-Type") != "video/mp4" || body != "segment" {
		t.Errorf("segment: %d %q", r.StatusCode, body)
	}
	if r, body := ask("/live/back%20yard/still.jpg"); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/jpeg" || body != "jpeg" {
		t.Errorf("still: %d %q", r.StatusCode, body)
	}
	if r, _ := ask("/live/player.js"); r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("player: %d", r.StatusCode)
	}
	f.starting = true
	if r, body := ask("/live/back%20yard/small/index.m3u8"); r.StatusCode != 503 || strings.TrimSpace(body) != "starting" || r.Header.Get("Retry-After") == "" {
		t.Errorf("starting: %d %q", r.StatusCode, body)
	}
	if r, _ := ask("/live/back%20yard/still.jpg"); r.StatusCode != 503 {
		t.Errorf("no picture: %d", r.StatusCode)
	}
	for _, path := range []string{"/live/nobody/small/index.m3u8", "/live/nobody/still.jpg", "/live/back%20yard/huge/index.m3u8",
		"/live/back%20yard/small/..%2F..%2Fsecret", "/live/back%20yard/small/%2e%2e", "/live/back%20yard/small/other.txt"} {
		if r, body := ask(path); r.StatusCode != 404 && r.StatusCode != 400 {
			t.Errorf("%s: %d %q", path, r.StatusCode, body)
		}
	}
	// The same host rule as every other route: a stranger's name gets nothing,
	// and starts no relay.
	before := len(f.asked)
	for _, path := range []string{"/live", "/live/back%20yard/small/index.m3u8", "/live/back%20yard/still.jpg"} {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Host = "evil.example"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	if len(f.asked) != before {
		t.Error("a stranger's request reached the relay")
	}
}
