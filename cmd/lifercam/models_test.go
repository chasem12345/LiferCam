package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/listen"
	"lifercam/internal/models"
	"lifercam/internal/web"
)

const (
	testModel = "the picture model"
	testSound = "the sound model"
)

// testFiles is a modelFiles with one picture file and one sound file, served
// by a stand-in that answers 404 while ok is false.
func testFiles(t *testing.T, on bool) (*modelFiles, *atomic.Bool, *atomic.Int32) {
	t.Helper()
	ok, asked := &atomic.Bool{}, &atomic.Int32{}
	ok.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		switch {
		case !ok.Load():
			http.NotFound(w, r)
		case r.URL.Path == "/model.onnx":
			io.WriteString(w, testModel)
		default:
			io.WriteString(w, testSound)
		}
	}))
	t.Cleanup(srv.Close)
	man := &models.Manifest{Edition: "test"}
	add := func(name, part, body string) {
		s := sha256.Sum256([]byte(body))
		sum, n := hex.EncodeToString(s[:]), int64(len(body))
		man.Downloads = append(man.Downloads, models.Download{Name: name, Kind: models.Plain, From: models.FromRelease, URL: srv.URL + "/" + name, Bytes: n, SHA256: sum})
		man.Files = append(man.Files, models.File{Path: name, Part: part, Download: name, Bytes: n, SHA256: sum, Needed: true})
	}
	add("model.onnx", models.Images, testModel)
	add("ear.onnx", models.Sound, testSound)
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	return &modelFiles{manifest: man, dir: dir, on: on, log: log, again: 50 * time.Millisecond, look: 10 * time.Millisecond,
		fetcher: &models.Fetcher{Dir: dir, Manifest: man, UserAgent: "LiferCam/test", Log: log, Retries: []time.Duration{}}}, ok, asked
}

func noProxy() netip.Addr { return netip.Addr{} }

// get asks the waiting page over the page's server, as a browser would.
func get(t *testing.T, address, path string) (int, string) {
	t.Helper()
	resp, err := http.Get("http://" + address + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func freeAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("never: " + what)
}

func TestNothingIsAskedWhenTheFilesAreThere(t *testing.T) {
	m, _, asked := testFiles(t, true)
	os.WriteFile(filepath.Join(m.dir, "model.onnx"), []byte(testModel), 0o644)
	err := m.ensure(context.Background(), true, func() error { t.Error("the waiting page was put up"); return nil })
	if err != nil || asked.Load() != 0 {
		t.Fatalf("error %v, %d requests", err, asked.Load())
	}
}

// Files that differ are used as they are when fetching is off or fails.
func TestAFileThatDiffersDoesNotStopTheStart(t *testing.T) {
	for _, on := range []bool{false, true} {
		m, ok, _ := testFiles(t, on)
		ok.Store(false)
		p := filepath.Join(m.dir, "model.onnx")
		os.WriteFile(p, []byte("my own"), 0o644)
		if err := m.ensure(context.Background(), true, func() error { return nil }); err != nil {
			t.Fatalf("on=%v: %v", on, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "my own" {
			t.Errorf("on=%v: the file was changed", on)
		}
	}
}

func TestWithoutAPageAMissingFileIsAnError(t *testing.T) {
	for on, want := range map[bool]string{false: "Downloading is turned off", true: "404 Not Found"} {
		m, ok, asked := testFiles(t, on)
		ok.Store(false)
		err := m.ensure(context.Background(), false, func() error { return nil })
		if err == nil || !strings.Contains(err.Error(), "model.onnx") || !strings.Contains(err.Error(), want) ||
			!strings.Contains(err.Error(), "docs/docker.md") {
			t.Errorf("on=%v: %v", on, err)
		}
		if !on && asked.Load() != 0 {
			t.Errorf("asked %d times with fetching off", asked.Load())
		}
	}
}

// The page is up and says what is wrong; the download is tried again, and the
// start goes on once it works, with the same address serving the usual page.
func TestThePageSaysWhatIsMissingAndTheStartGoesOn(t *testing.T) {
	m, ok, _ := testFiles(t, true)
	ok.Store(false)
	address, page := freeAddress(t), &pageServer{}
	defer page.down()
	done := make(chan error, 1)
	go func() {
		done <- m.ensure(context.Background(), true, func() error {
			return page.show(address, web.Waiting(nil, noProxy, version, time.Now(), m.waiting), m.log)
		})
	}()
	eventually(t, "the page says the file is missing", func() bool { return m.waiting().State == web.ModelsMissing })
	code, body := get(t, address, "/")
	if code != 200 || !strings.Contains(body, "model files are missing") || !strings.Contains(body, "model.onnx") || !strings.Contains(body, "404") {
		t.Errorf("the page: %d %s", code, body)
	}
	// The health check is answered, and other addresses are "not yet".
	if err := health(context.Background(), address); err != nil {
		t.Error(err)
	}
	if code, _ := get(t, address, "/settings"); code != http.StatusServiceUnavailable {
		t.Errorf("/settings answered %d", code)
	}
	req, _ := http.NewRequest("GET", "http://"+address+"/", nil)
	req.Host = "rebound.example"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("a stranger's name was answered")
	}
	ok.Store(true)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the start did not go on")
	}
	if code, body := get(t, address, "/"); code != 200 || !strings.Contains(body, "Loading the models") {
		t.Errorf("after the download: %d %s", code, body)
	}
	page.show(address, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the usual page") }), m.log)
	if _, body := get(t, address, "/"); body != "the usual page" {
		t.Errorf("the page was not swapped: %s", body)
	}
}

func TestTheWaitingPageShowsProgress(t *testing.T) {
	h := web.Waiting(nil, noProxy, version, time.Now(), func() web.ModelsWait {
		return web.ModelsWait{State: web.ModelsDownloading, Done: 100_000_000, Total: 400_000_000}
	})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/", nil))
	if body := w.Body.String(); !strings.Contains(body, "100 of 400 MB (25%)") {
		t.Errorf("%s", body)
	}
}

func TestFilesCopiedByHandAreNoticed(t *testing.T) {
	m, _, asked := testFiles(t, false)
	done := make(chan error, 1)
	go func() { done <- m.ensure(context.Background(), true, func() error { return nil }) }()
	eventually(t, "waiting", func() bool { return m.waiting().State == web.ModelsMissing })
	os.WriteFile(filepath.Join(m.dir, "model.onnx"), []byte(testModel), 0o644)
	select {
	case err := <-done:
		if err != nil || asked.Load() != 0 {
			t.Fatalf("error %v, %d requests", err, asked.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not noticed")
	}
}

func TestTheSoundFilesAreFetchedOnlyWithSoundOn(t *testing.T) {
	m, ok, asked := testFiles(t, true)
	var on atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.keepSound(ctx, func() listen.Status { return listen.Status{On: on.Load(), Model: config.SoundPerch} })
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond)
	if asked.Load() != 0 {
		t.Fatalf("asked with sound off")
	}
	ok.Store(false)
	on.Store(true)
	eventually(t, "the failure is said", func() bool { return strings.Contains(m.soundNote(), "could not be downloaded") })
	ok.Store(true)
	eventually(t, "fetched on a later try", func() bool {
		b, _ := os.ReadFile(filepath.Join(m.dir, "ear.onnx"))
		return string(b) == testSound && m.soundNote() == ""
	})
}

func TestTheEnvironmentAndTheSettingsTurnFetchingOff(t *testing.T) {
	load := func(raw string) *config.Config {
		p := filepath.Join(t.TempDir(), "lifercam.json")
		os.WriteFile(p, []byte(raw), 0o600)
		cfg, err := config.Load(p, false)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	log := slog.New(slog.DiscardHandler)
	for _, c := range []struct {
		raw, env string
		on       bool
	}{{`{}`, "", true}, {`{"fetchModels":false}`, "", false}, {`{}`, "off", false}, {`{}`, "on", true}} {
		t.Setenv(envFetch, c.env)
		m, err := newModelFiles(load(c.raw), "", "", log)
		if err != nil {
			t.Fatal(err)
		}
		if m.on != c.on {
			t.Errorf("%s %s=%q: on=%v", c.raw, envFetch, c.env, m.on)
		}
	}
}

// A names file or a place pack that the settings take from elsewhere is not
// downloaded.
func TestFilesTakenFromElsewhereAreLeftOut(t *testing.T) {
	dir := t.TempDir()
	names := filepath.Join(dir, "bird_names_v2026.json")
	os.WriteFile(names, []byte("{}"), 0o644)
	cfg := &config.Config{Models: filepath.Join(dir, "models"), Names: names, Places: filepath.Join(dir, "places.pack")}
	m, err := newModelFiles(cfg, "", "", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if !m.skip["bird_names_v2026.json"] || !m.skip["places.pack"] || m.skip["yolox_s.onnx"] {
		t.Errorf("left out: %v", m.skip)
	}
	cfg = &config.Config{Models: filepath.Join(dir, "models"), Names: filepath.Join(dir, "not-there.json"), Places: filepath.Join(dir, "models", "places.pack")}
	if m, err = newModelFiles(cfg, "", "", m.log); err != nil || len(m.skip) != 0 {
		t.Errorf("a new install leaves out %v (%v)", m.skip, err)
	}
}
