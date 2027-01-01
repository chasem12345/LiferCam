package main

// Having the model files in place (internal/models): on a start, before the
// models are loaded, and for sound, in the background while the cameras are
// watched.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/listen"
	"lifercam/internal/models"
	"lifercam/internal/web"
)

// The environment's say about fetching: for Docker, where it must be possible
// before there is a settings file, and for forks, mirrors and tests.
const (
	envFetch     = "LIFERCAM_FETCH_MODELS" // "off" fetches nothing
	envModelsURL = "LIFERCAM_MODELS_URL"   // a folder holding the release's files
	envYoloxURL  = "LIFERCAM_YOLOX_URL"    // the whole address of yolox_s.onnx
)

// pageServer is the local page's server. What it shows can be swapped, so that
// the page that waits for the models gives way to the usual one without the
// address ever being let go.
type pageServer struct {
	shown atomic.Pointer[http.Handler]
	hs    *http.Server
}

func (p *pageServer) show(address string, h http.Handler, log *slog.Logger) error {
	p.shown.Store(&h)
	if p.hs != nil {
		return nil
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("the page cannot be served on %s: %w", address, err)
	}
	p.hs = &http.Server{ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*p.shown.Load()).ServeHTTP(w, r) })}
	go p.hs.Serve(ln) //nolint:errcheck // it ends when the server is shut down
	log.Info("the page is up", "address", "http://"+ln.Addr().String())
	return nil
}

func (p *pageServer) down() {
	if p.hs == nil {
		return
	}
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p.hs.Shutdown(c) //nolint:errcheck // the program is ending
}

type modelFiles struct {
	manifest *models.Manifest
	fetcher  *models.Fetcher
	dir      string
	// on says whether the program may download by itself.
	on   bool
	skip map[string]bool // files the settings take from elsewhere
	log  *slog.Logger

	// how long after a failed download the next is tried, and how often the
	// folder is looked at for files copied by hand.
	again, look time.Duration

	mu    sync.Mutex
	state web.ModelsWait
	sound soundFetch
}

// soundFetch is how fetching the sound files stands, under modelFiles.mu.
type soundFetch struct {
	downloading bool
	problem     string
}

// newModelFiles takes the settings as the command line left them. names and
// finder are the -names and -finder-model flags.
func newModelFiles(cfg *config.Config, names, finder string, log *slog.Logger) (*modelFiles, error) {
	man, err := models.BuiltIn()
	if err != nil {
		return nil, err
	}
	m := &modelFiles{manifest: man, dir: cfg.Models, on: cfg.FetchModels, skip: map[string]bool{}, log: log,
		again: 10 * time.Minute, look: 10 * time.Second,
		fetcher: &models.Fetcher{Dir: cfg.Models, Manifest: man, UserAgent: "LiferCam/" + version, Log: log,
			ReleaseURL: os.Getenv(envModelsURL), UpstreamURL: os.Getenv(envYoloxURL)}}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envFetch))) {
	case "off", "false", "no", "0":
		m.on = false
	}
	if finder != "" {
		m.skip["yolox_s.onnx"] = true
	}
	if cfg.Places != filepath.Join(cfg.Models, "places.pack") {
		m.skip["places.pack"] = true
	}
	// A names file that is there, outside the models folder, is the one used.
	outside := filepath.Dir(cfg.Names) != filepath.Clean(cfg.Models)
	_, err = os.Stat(cfg.Names)
	for _, f := range man.Files {
		if strings.HasPrefix(f.Path, "bird_names_") && (names != "" || (outside && err == nil)) {
			m.skip[f.Path] = true
		}
	}
	return m, nil
}

// waiting is what the waiting page shows.
func (m *modelFiles) waiting() web.ModelsWait {
	m.mu.Lock()
	s := m.state
	m.mu.Unlock()
	if s.State == web.ModelsDownloading {
		s.Done, s.Total = m.fetcher.Progress()
	}
	return s
}

func (m *modelFiles) set(state, problem string) {
	m.mu.Lock()
	m.state = web.ModelsWait{State: state, Problem: problem}
	m.mu.Unlock()
}

// missingText says what is missing and what can be done.
func (m *modelFiles) missingText(absent []models.File, failed error) string {
	s := fmt.Sprintf("Model files are missing from %s: %s.", m.dir, models.Names(absent))
	switch {
	case failed != nil:
		s += fmt.Sprintf(" Downloading them failed: %v. LiferCam tries again in %d minutes, or at once when it is restarted.", failed, int(m.again.Minutes()))
		s += " You can also copy them into the folder by hand (docs/docker.md)."
	default:
		s += " Downloading is turned off. Either turn it on (\"fetchModels\": true in lifercam.json, and no " + envFetch + "=off) and restart, or copy the files into the folder by hand (docs/docker.md)."
	}
	return s
}

// fetch is Fetch with a line in the log now and then.
func (m *modelFiles) fetch(ctx context.Context, want []models.File) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				got, total := m.fetcher.Progress()
				m.log.Info("downloading model files", "megabytes", got/1_000_000, "of", total/1_000_000)
			}
		}
	}()
	return m.fetcher.Fetch(ctx, want)
}

// ensure returns once the picture files are there. Files that are all there
// with the right sizes are taken as they are, and nothing is asked of anyone.
// Otherwise show is called (to put up the waiting page) and what is missing or
// differs is downloaded. With wait, a failure is said on the page and the
// program stays, trying again and watching for files copied by hand; without,
// it is returned.
func (m *modelFiles) ensure(ctx context.Context, wait bool, show func() error) error {
	need := m.manifest.Needed(models.Images, m.skip)
	wrong := models.Wrong(m.dir, need)
	if len(wrong) == 0 {
		return nil
	}
	if !m.on && len(models.Absent(m.dir, need)) == 0 {
		m.log.Warn("some model files differ from this version's; they are used as they are, as downloading is turned off", "files", models.Names(wrong))
		return nil
	}
	m.set(web.ModelsDownloading, "")
	if err := show(); err != nil {
		return err
	}
	defer m.set(web.ModelsLoading, "")
	for {
		var failed error
		if m.on {
			m.set(web.ModelsDownloading, "")
			if failed = m.fetch(ctx, models.Wrong(m.dir, need)); failed == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		absent := models.Absent(m.dir, need)
		if len(absent) == 0 {
			// An older version's files are better than not watching.
			m.log.Warn("the model files could not be brought up to date; the ones there are used", "error", failed)
			return nil
		}
		text := m.missingText(absent, failed)
		if !wait {
			return errors.New(text)
		}
		m.set(web.ModelsMissing, text)
		m.log.Error(text)
		if err := m.await(ctx, need); err != errTryAgain {
			return err
		}
	}
}

var errTryAgain = errors.New("try again")

// await returns nil when the files have been copied in by hand, errTryAgain
// when it is time to try downloading again, and ctx's error when that ends.
func (m *modelFiles) await(ctx context.Context, need []models.File) error {
	t := time.NewTicker(m.look)
	defer t.Stop()
	var again <-chan time.Time
	if m.on {
		again = time.After(m.again)
	}
	last := ""
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-again:
			return errTryAgain
		case <-t.C:
		}
		if len(models.Wrong(m.dir, need)) == 0 {
			return nil
		}
		// All there but not this version's: taken once they stop growing.
		now := sizes(m.dir, need)
		if len(models.Absent(m.dir, need)) == 0 && now == last {
			return nil
		}
		last = now
	}
}

func sizes(dir string, files []models.File) string {
	var b strings.Builder
	for _, f := range files {
		if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path))); err == nil {
			fmt.Fprint(&b, st.Size())
		}
		b.WriteByte(' ')
	}
	return b.String()
}

// fetchAll is -fetch-models: every file is read and checked, and what is
// missing or differs is downloaded, whatever the setting says.
func (m *modelFiles) fetchAll(ctx context.Context, sound bool) error {
	need := m.manifest.Needed(models.Images, m.skip)
	if sound {
		need = append(need, m.manifest.Needed(models.Sound, m.skip)...)
	}
	m.log.Info("checking the model files", "folder", m.dir, "sound", sound)
	want := models.Different(m.dir, need)
	if len(want) == 0 {
		m.log.Info("the model files are all there and match; nothing was downloaded")
		return nil
	}
	return m.fetch(ctx, want)
}

// keepSound fetches the sound files when they are wanted and not there: the
// listening notices new files by itself. status is the listener's.
func (m *modelFiles) keepSound(ctx context.Context, status func() listen.Status) {
	need := m.manifest.Needed(models.Sound, m.skip)
	t := time.NewTicker(min(2*time.Second, m.look))
	defer t.Stop()
	var retryAt time.Time
	was := false
	for {
		st := status()
		wanted := m.on && st.On && st.Model == config.SoundPerch
		if wanted && !was {
			retryAt = time.Time{} // switching it on tries at once
		}
		was = wanted
		if wanted && !time.Now().Before(retryAt) {
			if wrong := models.Wrong(m.dir, need); len(wrong) > 0 {
				m.setSound(soundFetch{downloading: true})
				err := m.fetch(ctx, wrong)
				switch {
				case ctx.Err() != nil:
					return
				case err != nil:
					retryAt = time.Now().Add(m.again)
					m.log.Error("the sound files could not be downloaded", "error", err, "triedAgainIn", m.again)
					m.setSound(soundFetch{problem: fmt.Sprintf("the sound files could not be downloaded: %v. LiferCam tries again in %d minutes; they can also be copied in by hand (docs/docker.md).", err, int(m.again.Minutes()))})
				default:
					m.setSound(soundFetch{})
				}
			} else {
				m.setSound(soundFetch{})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *modelFiles) setSound(s soundFetch) {
	m.mu.Lock()
	m.sound = s
	m.mu.Unlock()
}

// soundNote is what the Settings page says of that, "" for nothing.
func (m *modelFiles) soundNote() string {
	m.mu.Lock()
	s := m.sound
	m.mu.Unlock()
	if s.downloading {
		done, total := m.fetcher.Progress()
		if total > 0 {
			return fmt.Sprintf("the sound files are being downloaded (%d of %d MB).", done/1_000_000, total/1_000_000)
		}
		return "the sound files are being downloaded."
	}
	return s.problem
}

// waitingPage is the page that stands in while the picture files are fetched.
func (m *modelFiles) waitingPage(cfg *config.Config, started time.Time) http.Handler {
	proxy, _ := config.ParseProxyFrom(cfg.ProxyFrom)
	return web.Waiting(cfg.Hosts, func() netip.Addr { return proxy }, version, started, m.waiting)
}
