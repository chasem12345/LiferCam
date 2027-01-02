// Command lifercam watches cameras (or replays recordings), finds and names
// the birds, and shows the visits on a local page.
//
//	lifercam                         watch every camera in the settings file
//	lifercam -camera feeder          watch one of them
//	lifercam -replay a.mkv,b.mkv     work through recordings, as fast as it can
//	lifercam -serve-only             only show what earlier runs recorded
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/box"
	"lifercam/internal/capture"
	"lifercam/internal/clip"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/hires"
	"lifercam/internal/homeassistant"
	"lifercam/internal/keep"
	"lifercam/internal/listen"
	"lifercam/internal/ort"
	"lifercam/internal/pipeline"
	"lifercam/internal/setup"
	"lifercam/internal/sound"
	"lifercam/internal/soundclip"
	"lifercam/internal/store"
	"lifercam/internal/track"
	"lifercam/internal/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "lifercam:", err)
		os.Exit(1)
	}
}

type finder struct{ m *birdid.Model }

func (f finder) Find(ctx context.Context, det []byte, scale float64) ([]core.Detection, error) {
	return f.m.DetectDet(ctx, det, scale)
}

// refinder looks for the birds in a picture cut from the better stream.
type refinder struct{ m *birdid.Model }

func (r refinder) FindIn(ctx context.Context, img *image.RGBA) ([]core.Detection, error) {
	dets, _, err := r.m.Detect(ctx, img)
	if err != nil {
		return nil, err
	}
	kept := dets[:0]
	for _, d := range dets {
		if d.Score >= r.m.MinScore {
			kept = append(kept, d)
		}
	}
	return kept, nil
}

type namer struct {
	m       *birdid.Model
	allowed *birdid.Allowed
	where   *where // when it has a place, that replaces allowed
	topN    int
	off     bool // bench: name nothing, to see what the rest costs
}

func (n namer) Name(ctx context.Context, crops []*image.RGBA) ([]core.Candidate, error) {
	if n.off {
		return nil, nil
	}
	var res *birdid.Named
	var err error
	if place := n.where.Place(); place != nil {
		res, err = n.m.NameCropsPlace(ctx, crops, place, n.topN)
	} else {
		res, err = n.m.NameCrops(ctx, crops, n.allowed, n.topN)
	}
	if err != nil {
		return nil, err
	}
	return res.Candidates, nil
}

type sink struct {
	st  *store.Store
	run string
}

func (s sink) Track(tr core.Track, note string) error { return s.st.SaveTrack(s.run, tr, note) }
func (s sink) Visit(v core.Visit, closed bool) error  { return s.st.SaveVisit(s.run, v, closed) }

// hassSink tells Home Assistant of each closed visit of a live run, once it is
// saved.
type hassSink struct {
	sink
	hass *homeassistant.Bridge
}

func (s hassSink) Visit(v core.Visit, closed bool) error {
	err := s.sink.Visit(v, closed)
	if err == nil && closed {
		s.hass.Visit(s.run, v)
	}
	return err
}

// hassLink is the bridge as the Settings page uses it.
type hassLink struct{ *homeassistant.Bridge }

func (hassLink) Test(ctx context.Context, cfg config.MQTT) error { return homeassistant.Test(ctx, cfg) }

// hassCameras pairs the cameras in the settings with how they are doing.
func hassCameras(cams []config.Camera, health []box.Health) []homeassistant.Camera {
	watching := map[string]bool{}
	for _, h := range health {
		watching[h.Name] = h.State == box.Watching
	}
	out := make([]homeassistant.Camera, 0, len(cams))
	for _, c := range cams {
		out = append(out, homeassistant.Camera{Name: c.Name, Watching: watching[c.Name]})
	}
	return out
}

// soundSpec is the sound model of one soundModel word, with its files in the
// models folder.
func soundSpec(name, models, edition string, card bool, log *slog.Logger) listen.Spec {
	if name == config.SoundBirdnet3 {
		return listen.Spec{Name: name, Dir: filepath.Join(models, "sound-birdnet3"), Files: []string{sound.V3File, sound.V3LabelFile},
			Shape: sound.V3Shape, Load: loadSoundV3(edition, card)}
	}
	return listen.Spec{Name: config.SoundPerch, Dir: filepath.Join(models, "sound"), Load: loadSound(edition, card, log)}
}

// soundLink is the listening as the Settings page uses it.
type soundLink struct {
	*listen.Hub
	spec func(name string) listen.Spec
	// fetch says how fetching the sound files stands.
	fetch func() string
}

// Status adds that to how listening is going.
func (l soundLink) Status() listen.Status {
	st := l.Hub.Status()
	if l.fetch != nil {
		st.Fetch = l.fetch()
	}
	return st
}

func (l soundLink) SetModel(name string) { l.Hub.SetModel(l.spec(name)) }

// loadSoundV3 is loadSound for the second model.
func loadSoundV3(edition string, card bool) func(string) (listen.Model, error) {
	return func(dir string) (listen.Model, error) {
		m, err := sound.LoadV3(dir, sound.Options{Threads: 1, CUDA: card})
		if err != nil {
			return nil, err
		}
		if m.Labels.Edition != edition {
			m.Close()
			return nil, fmt.Errorf("the sound files are for the species list %s and the picture files for %s", m.Labels.Edition, edition)
		}
		return m, nil
	}
}

// loadSound loads the sound model, on one thread so that the pictures keep the
// processor. Its species ids must be those of the same edition as the picture
// namer's, or the place would leave out the wrong ones.
func loadSound(edition string, card bool, log *slog.Logger) func(string) (listen.Model, error) {
	return func(dir string) (listen.Model, error) {
		m, err := sound.Load(dir, sound.Options{Threads: 1, CUDA: card})
		if err != nil {
			return nil, err
		}
		if m.CardNote != "" {
			log.Warn(m.CardNote, "model", "sound")
		} else if card {
			log.Info("the sound model is loaded", "runsOn", m.On)
		}
		if m.Labels.Edition != edition {
			m.Close()
			return nil, fmt.Errorf("the sound files are for the species list %s and the picture files for %s", m.Labels.Edition, edition)
		}
		return m, nil
	}
}

// saveHeard keeps the runs of sound a camera has finished. Only runs with a
// time on the clock can be filed, which a live camera's always have.
func saveHeard(st *store.Store, run string) func(string, []sound.Run) error {
	return func(camera string, runs []sound.Run) error {
		heard := make([]store.Heard, 0, len(runs))
		for _, r := range runs {
			if r.Start.IsZero() {
				continue
			}
			heard = append(heard, store.Heard{Camera: camera, Species: r.ID, Start: r.Start, End: r.End, P: r.P, Windows: r.Windows, Held: r.Held})
		}
		return st.SaveHeard(run, heard)
	}
}

// stamped finds a start time in a recording's name, as lcrecord writes it:
// <camera>-20261223-101500.mkv, in this computer's time zone.
var stamped = regexp.MustCompile(`(\d{8})-(\d{6})`)

func fileStart(path string) time.Time {
	if m := stamped.FindStringSubmatch(filepath.Base(path)); m != nil {
		if t, err := time.ParseInLocation("20060102150405", m[1]+m[2], time.Local); err == nil {
			return t
		}
	}
	return time.Time{} // capture then uses the file's modified time
}

// startOf is the time of a recording's first frame: the one in its name, or
// failing that the file's modified time (what capture falls back to as well).
func startOf(path string) time.Time {
	if t := fileStart(path); !t.IsZero() {
		return t
	}
	if st, err := os.Stat(path); err == nil {
		return st.ModTime()
	}
	return time.Time{}
}

// cameraNames is how the log says which cameras are watched: their names, never
// their addresses.
func cameraNames(cams []config.Camera) string {
	names := make([]string, len(cams))
	for i, c := range cams {
		names[i] = c.Name
	}
	return strings.Join(names, ", ")
}

// logFigures writes how each camera is doing, when the log is set to
// everything.
func logFigures(log *slog.Logger, health []box.Health) {
	for _, h := range health {
		args := []any{"camera", h.Name, "state", h.State, "picturesPerSecond", fmt.Sprintf("%.1f", h.Rate),
			"dropped", h.Dropped, "reconnects", h.Restarts, "lastFailure", h.Failure}
		if h.Sound != nil {
			args = append(args, "sound", h.Sound.State, "soundDropped", h.Sound.Dropped)
		}
		log.Debug("the camera's figures", args...)
	}
}

// source is one camera's frames with the figures of whatever feeds them.
type source struct {
	name   string
	frames <-chan *core.Frame
	stats  func() capture.Stats
	wait   func() error // why the frames ended, once they have
}

// chain plays files one after another as one camera.
func chain(ctx context.Context, camera string, files []string, fps float64, maxWidth int, windows []core.Window, realtime bool) source {
	out := make(chan *core.Frame)
	var mu sync.Mutex
	var cur *capture.Source
	var total capture.Stats
	var endErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(out)
		for _, f := range files {
			src, err := capture.Open(ctx, capture.Options{Camera: camera, File: f, FPS: fps, MaxWidth: maxWidth, Windows: windows, Realtime: realtime, Start: startOf(f)})
			if err != nil {
				endErr = fmt.Errorf("the recording %s cannot be played: %w", f, err)
				return
			}
			mu.Lock()
			cur = src
			mu.Unlock()
			for fr := range src.Frames() {
				select {
				case out <- fr:
				case <-ctx.Done():
					fr.Release()
				}
			}
			err = src.Err()
			s := src.Stats()
			src.Close()
			mu.Lock()
			cur = nil
			total.Delivered += s.Delivered
			total.Dropped += s.Dropped
			mu.Unlock()
			if err != nil && ctx.Err() == nil {
				endErr = fmt.Errorf("the recording %s stopped early: %w", f, err)
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
	}()
	return source{name: camera, frames: out,
		stats: func() capture.Stats {
			mu.Lock()
			defer mu.Unlock()
			s := total
			if cur != nil {
				c := cur.Stats()
				s.Delivered += c.Delivered
				s.Dropped += c.Dropped
			}
			return s
		},
		wait: func() error { <-done; return endErr },
	}
}

func run() error {
	var (
		cfgPath    = flag.String("config", "", "settings file (default "+config.DefaultPath+")")
		camName    = flag.String("camera", "", "watch only this camera; with -replay, the name the recordings are filed under")
		replay     = flag.String("replay", "", "recordings to work through in order, comma separated, in place of live cameras")
		better     = flag.String("replay-better", "", "with -replay: recordings of the same camera's large stream, as many and in the same order; the birds' pictures are taken from these")
		month      = flag.Int("month", 0, "with the country setting: name by this month's birds, 1 to 12 (default: a live run follows the clock, a replay takes the month of its first recording)")
		trackGate  = flag.Float64("track-gate", 0, "bench: how many box sizes a bird may move between two frames and still be the same bird (default: the tracker's own)")
		trackGap   = flag.Float64("track-gap-gate", 0, "bench: the same, for a bird the finder lost sight of for a moment; below zero for no such rule (default: the tracker's own)")
		minSide    = flag.Float64("min-side", 0, "bench: the smallest bird that is kept, its longer side in points of the frame (default: the program's own)")
		region     = flag.Float64("better-region", 0, "how many times the bird's size the square is that the large stream is searched in (default 4)")
		windowAt   = flag.String("window", "", "with -replay: look for birds only in this part of the picture, x0,y0,x1,y1 as shares of it from 0 to 1; several parts are separated by ; (default: the camera's setting)")
		realtime   = flag.Bool("realtime", false, "with -replay: play at the recording's own speed")
		fps        = flag.Float64("fps", 0, "frames a second to look at (default: the camera's setting, or 5)")
		alwaysFind = flag.Bool("always-find", false, "run the bird finder on every frame, ignoring the motion check")
		noNames    = flag.Bool("no-names", false, "bench: find and follow the birds but name none, to see what a box costs without the namer")
		serveOnly  = flag.Bool("serve-only", false, "only show the page for earlier runs")
		keepUp     = flag.Bool("keep-serving", false, "with -replay: keep the page up after the recordings are done")
		listenAt   = flag.String("listen", "", "address of the local page (default from the settings, 127.0.0.1:8090)")
		noWeb      = flag.Bool("no-web", false, "do not serve the page")
		dataDir    = flag.String("data", "", "folder for the database and pictures (default from the settings, ~/lifercam/data)")
		clipFolder = flag.String("clip-folder", "", "folder for video clips, a whole path to a folder that is there (default from the settings; empty keeps them in the data folder)")
		modelsDir  = flag.String("models", "", "folder with the model files, the names file and the place pack (default from the settings, ~/lifercam/models)")
		soundModel = flag.String("sound-model", "", "the model that names birds heard: perch or birdnet3 (default from the settings, perch)")
		findModel  = flag.String("finder-model", "", "bench: a bird finder .onnx file to use in place of the one in the models folder")
		findKind   = flag.String("finder-kind", birdid.FinderYOLOX, "bench: what kind the -finder-model file is: yolox or yolo26")
		namesFile  = flag.String("names", "", "the bird names file (default from the settings; with -models, the bird_names file in that folder when there is one)")
		hostNames  = flag.String("hosts", "", "more names the page may be opened by, comma separated (next to the settings' hosts)")
		proxyFrom  = flag.String("proxy-from", "", "the IP address of the Home Assistant machine, for its LiferCam Proxy app: requests from it may show the page under a path (default from the settings; others are answered as always)")
		fetchOnly  = flag.Bool("fetch-models", false, "download the model files that are missing or differ, check them all, and stop")
		healthOnly = flag.Bool("health", false, "ask the running program's page on this machine whether it answers (with -listen when it is not 127.0.0.1:8090), and stop: for Docker's health check")
	)
	flag.Parse()
	if *healthOnly {
		return health(context.Background(), healthAddress(*listenAt))
	}
	// How much is written; the settings say, and the Settings page changes it.
	var level slog.LevelVar
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: &level}))
	started := time.Now()

	isReplay := *replay != ""
	var replayWindows []core.Window
	if *windowAt != "" {
		if !isReplay {
			return errors.New("-window goes with -replay; a live camera's window is set on its Settings page")
		}
		list, err := config.ParseWindows(*windowAt)
		if err != nil {
			return fmt.Errorf("-window: %w", err)
		}
		replayWindows = list
	}
	// No settings file is fine: a first start has none, and the Settings page
	// makes it.
	cfg, err := config.Load(*cfgPath, true)
	if err != nil {
		return err
	}
	level.Set(config.SlogLevel(cfg.LogLevel))
	// What the Settings page starts from, before the command line has its say.
	fromFile := *cfg
	if *listenAt != "" {
		cfg.Listen = *listenAt
	}
	if *dataDir != "" {
		cfg.Data = config.Expand(*dataDir)
	}
	// The flag, unlike the setting, holds for as long as the program runs.
	flagFolder := ""
	if *clipFolder != "" {
		flagFolder = filepath.Clean(config.Expand(*clipFolder))
		if !filepath.IsAbs(flagFolder) {
			return fmt.Errorf("-clip-folder must be a whole path, starting with /, not %q", *clipFolder)
		}
		cfg.ClipFolder = flagFolder
	}
	if *modelsDir != "" {
		// A box that keeps everything it is given in one folder (the Docker
		// image's /models): the place pack and the names file are looked for there
		// too, unless the settings say where they are.
		was := cfg.Models
		cfg.Models = config.Expand(*modelsDir)
		if cfg.Places == filepath.Join(was, "places.pack") {
			cfg.Places = filepath.Join(cfg.Models, "places.pack")
		}
	}
	// The flag, unlike the setting, holds for as long as the program runs.
	flagProxy := ""
	if *proxyFrom != "" {
		a, err := config.ParseProxyFrom(*proxyFrom)
		if err != nil {
			return fmt.Errorf("-proxy-from must be one IP address, not %q", *proxyFrom)
		}
		flagProxy = a.String()
		cfg.ProxyFrom = flagProxy
	}
	if *soundModel != "" {
		if !config.ValidSoundModel(*soundModel) {
			return fmt.Errorf("-sound-model must be perch or birdnet3, not %q", *soundModel)
		}
		cfg.SoundModel = *soundModel
	}
	if *namesFile != "" {
		cfg.Names = config.Expand(*namesFile)
	}
	for _, h := range strings.Split(*hostNames, ",") {
		if h = strings.TrimSpace(h); h != "" {
			cfg.Hosts = append(cfg.Hosts, h)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The model files first: everything below reads them. A copy that only
	// shows earlier days fetches nothing.
	files, err := newModelFiles(cfg, *namesFile, *findModel, log)
	if err != nil {
		return err
	}
	if *fetchOnly {
		return files.fetchAll(ctx, cfg.Sound && cfg.SoundModel == config.SoundPerch)
	}
	page := &pageServer{}
	defer page.down()
	// What goes on beside the cameras is ended and waited for, so that a
	// download stopped half way leaves no file behind.
	var background sync.WaitGroup
	backgroundCtx, endBackground := context.WithCancel(ctx)
	defer func() { endBackground(); background.Wait() }()
	if !*serveOnly {
		wait := !isReplay && !*noWeb
		err := files.ensure(ctx, wait, func() error {
			if !wait {
				return nil
			}
			return page.show(cfg.Listen, files.waitingPage(cfg, started), log)
		})
		if ctx.Err() != nil {
			return nil // asked to stop while downloading
		}
		if err != nil {
			return err
		}
	}
	if _, err := os.Stat(cfg.Names); err != nil && *namesFile == "" {
		if found, _ := filepath.Glob(filepath.Join(cfg.Models, "bird_names_*.json")); len(found) > 0 {
			cfg.Names = found[len(found)-1]
		}
	}
	st, err := store.Open(cfg.Data)
	if err != nil {
		return err
	}
	defer st.Close()
	st.SetLog(log)
	// Once in a database's life: the birds heard before they counted are not
	// handed to the owner to check.
	if n, ran, err := st.AnswerHeardOnce(); err != nil {
		return err
	} else if ran && n > 0 {
		log.Info("birds heard now count: species already heard were answered yes once, so they do not wait on Check", "species", n)
	}
	st.SetClipFolder(cfg.ClipFolder)
	names, err := birdid.ReadNames(cfg.Names)
	if err != nil {
		return err
	}

	book, err := web.ReadNameBook(cfg.Names)
	if err != nil {
		return err
	}
	srv := &web.Server{Store: st, Names: book, CouldBeMin: cfg.CouldBeMin, NameMin: cfg.NameMin, Hosts: cfg.Hosts,
		Version: version, Build: build(), Started: started}
	// A live run replaces this with the setting as Settings has it.
	fixedProxy, _ := config.ParseProxyFrom(cfg.ProxyFrom)
	srv.ProxyFrom = func() netip.Addr { return fixedProxy }
	info := newAbout(cfg, isReplay, log)
	defer info.Close()
	srv.About = info
	// Heard birds' sounds are cleaned up as they are played, also when this copy
	// only shows earlier days.
	srv.Clean = func(ctx context.Context, path string) ([]byte, error) { return soundclip.Clean(ctx, "ffmpeg", path) }
	srv.Where = func() web.Whereabouts {
		return web.Whereabouts{Country: cfg.Country, State: cfg.State, Latitude: cfg.Latitude, Longitude: cfg.Longitude}
	}
	serve := func() error {
		if *noWeb {
			return nil
		}
		return page.show(cfg.Listen, srv.Handler(), log)
	}

	if *serveOnly {
		srv.Months = regionMonths(cfg.Places, func() (string, string) { return cfg.Country, cfg.State }, log)
		if err := serve(); err != nil {
			return err
		}
		defer page.down() // before the store closes
		<-ctx.Done()
		return nil
	}

	// The cameras or recordings to work through.
	var sources []source
	mode, watched := "live", ""
	var betterRecs []hires.Recording // a replay's recordings of the large stream
	var replayStart time.Time        // when a replay's first recording began
	var liveCams []config.Camera     // the cameras of a live run, as the settings list them
	if isReplay {
		mode = "replay"
		files := strings.Split(*replay, ",")
		for i := range files {
			files[i] = config.Expand(strings.TrimSpace(files[i]))
			if _, err := os.Stat(files[i]); err != nil {
				return fmt.Errorf("the recording %s cannot be read: %w", files[i], err)
			}
		}
		replayStart = startOf(files[0])
		name := *camName
		if name == "" {
			name = "replay"
		}
		rate, width := *fps, 0
		if cam, ok := cfg.Camera(name); ok {
			if rate <= 0 {
				rate = cam.FPS
			}
			width = cam.MaxWidth
			if *windowAt == "" {
				replayWindows = cam.Boxes()
			}
		}
		if rate <= 0 {
			rate = 5
		}
		sources = append(sources, chain(ctx, name, files, rate, width, replayWindows, *realtime))
		watched = fmt.Sprintf("%s: %d recordings, first %s", name, len(files), filepath.Base(files[0]))
		if *better != "" {
			large := strings.Split(*better, ",")
			if len(large) != len(files) {
				return fmt.Errorf("-replay-better names %d recordings and -replay %d: each recording needs its match, in the same order", len(large), len(files))
			}
			for i, p := range large {
				p = config.Expand(strings.TrimSpace(p))
				if _, err := os.Stat(p); err != nil {
					return fmt.Errorf("the recording %s cannot be read: %w", p, err)
				}
				betterRecs = append(betterRecs, hires.Recording{Path: p, Start: startOf(files[i])})
			}
			watched += fmt.Sprintf("; pictures from %d recordings of the large stream, first %s", len(large), filepath.Base(betterRecs[0].Path))
		}
	} else {
		liveCams = cfg.Cameras
		if *camName != "" {
			cam, ok := cfg.Camera(*camName)
			if !ok {
				return fmt.Errorf("the settings have no camera called %q", *camName)
			}
			liveCams = []config.Camera{cam}
		}
		if len(liveCams) == 0 {
			log.Info("the settings name no camera yet; the page stays up")
		}
		// A live run is known by its cameras' names: an address, even with its
		// password hidden, is kept in the settings file only.
		watched = cameraNames(liveCams)
	}

	// The models.
	// The finder runs on every frame, so it gets few threads a run and a
	// copy for each run that goes on at once (two cameras, or a frame and a
	// look at the large stream). A threads setting is taken for both.
	opts := birdid.Options{Options: birdid.DefaultOptions(), FinderThreads: birdid.DefaultFinderThreads(), MaxFinders: birdid.DefaultMaxFinders()}
	if cfg.Threads > 0 {
		opts.Threads, opts.FinderThreads = cfg.Threads, cfg.Threads
	}
	opts.FinderCUDA = cfg.GPU == config.GPUFinder || cfg.GPU == config.GPUAll
	opts.NamerCUDA = cfg.GPU == config.GPUAll
	opts.FinderKind = *findKind
	if *findModel != "" {
		opts.FinderModel = config.Expand(*findModel)
	}
	opts.Log = log
	t0 := time.Now()
	model, err := birdid.LoadWith(cfg.Models, opts)
	if err != nil {
		return err
	}
	defer model.Close()
	var allowed *birdid.Allowed
	speciesNote := "every species"
	var speciesIDs []string
	if cfg.Species != "" {
		ids, err := birdid.ReadSpeciesList(cfg.Species)
		if err != nil {
			return err
		}
		speciesIDs = ids
		var missing int
		allowed, missing = model.Labels.Allow(ids)
		speciesNote = fmt.Sprintf("%d species from %s", allowed.Len(), filepath.Base(cfg.Species))
		if missing > 0 {
			log.Warn("some species in the list are not known to the namer", "count", missing)
		}
	}
	// The place: one saved answer, or the place pack with the country and state.
	// A live run follows the clock's month; a replay keeps the month of its first
	// recording, so the same files always give the same answer.
	placeMonth, fixedMonth := int(time.Now().Month()), false
	switch {
	case *month != 0:
		if *month < 1 || *month > 12 {
			return errors.New("-month must be 1 to 12")
		}
		placeMonth, fixedMonth = *month, true
	case isReplay:
		placeMonth, fixedMonth = int(replayStart.Month()), true
	}
	wh, err := openWhere(cfg, model.Labels, speciesIDs, names, placeMonth, fixedMonth, log)
	if err != nil {
		return err
	}
	if note := wh.Note(); note != "" {
		speciesNote = note
	}
	// The sound model is loaded later, when there is first a sound to score.
	soundOn := ort.OnProcessor
	if cfg.GPU == config.GPUAll {
		soundOn = ort.OnCard
	}
	finders := opts.MaxFinders
	if model.FinderOn() == ort.OnCard {
		finders = 1
	}
	log.Info("models loaded", "took", time.Since(t0).Round(time.Millisecond), "finderOn", model.FinderOn(), "namerOn", model.NamerOn, "soundAskedOn", soundOn, "threads", opts.Threads, "finderThreads", opts.FinderThreads, "finders", finders, "names", speciesNote, "stamp", model.Stamp())
	if model.CardNote != "" {
		log.Warn(model.CardNote)
	}

	// A live run can be given a place from the Settings page later.
	if wh == nil && !isReplay {
		wh = newWhere(cfg, model.Labels, speciesIDs, names, placeMonth, fixedMonth)
		wh.log = log
	}

	// With counts for a state, a bird never recorded in that state is not named
	// by the box: it waits for a person's yes. neverHere is that state, "" when
	// the rule cannot be applied.
	neverHere := ""
	if _, known := wh.Place().Recorded(""); known {
		neverHere = wh.Place().State()
		log.Info("a bird never recorded in the state waits for a yes", "state", neverHere)
	}

	start := time.Now()
	runID := store.NewRunID(start, mode)
	used := map[string]any{
		"threads": opts.Threads, "species": speciesNote, "model": model.Stamp(), "alwaysFind": *alwaysFind,
		"visitGapSeconds": cfg.VisitGapSeconds, "nameMin": cfg.NameMin, "couldBeMin": cfg.CouldBeMin,
		"firstMin": cfg.FirstMin, "firstSeconds": cfg.FirstSeconds, "better": len(betterRecs) > 0,
		"neverRecordedWaits": neverHere, "country": cfg.Country, "state": cfg.State, "placeMonth": wh.Month(),
	}
	switch {
	case len(replayWindows) == 1:
		used["window"] = replayWindows[0]
	case len(replayWindows) > 1:
		used["windows"] = replayWindows
	}
	settings, _ := json.Marshal(used)
	if err := st.BeginRun(store.Run{ID: runID, Started: start, Mode: mode, Source: watched, Settings: string(settings)}); err != nil {
		return err
	}
	log.Info("run started", "run", runID, "watching", watched)

	// The naming bar and the visit gap; in a live run the Settings page changes
	// them.
	naming := func() (float64, float64) { return cfg.NameMin, cfg.VisitGapSeconds }

	// Each camera's named areas of the picture; in a live run the Settings page
	// changes them.
	areas := func(camera string) []core.Area {
		cam, _ := cfg.Camera(camera)
		return cam.Areas.List()
	}

	// What every camera's pipeline starts from, live or replay.
	baseOptions := func(src source) (pipeline.Options, error) {
		nameMin, gap := naming()
		po := pipeline.Options{Camera: src.name, AlwaysFind: *alwaysFind, NameMin: nameMin, FirstMin: cfg.FirstMin}
		po.FirstFor = time.Duration(cfg.FirstSeconds * float64(time.Second))
		po.Areas = func() []core.Area { return areas(src.name) }
		po.Visit.Gap = time.Duration(gap * float64(time.Second))
		po.MinSide = *minSide
		if *trackGate > 0 || *trackGap != 0 {
			po.Track = track.DefaultOptions()
			if *trackGate > 0 {
				po.Track.GateCentre = *trackGate
			}
			if *trackGap != 0 { // below zero turns the tighter gate off
				po.Track.GateGap = *trackGap
			}
		}
		never := neverHere
		if mode == "live" {
			// The place may have changed since the program started.
			never = ""
			if _, known := wh.Place().Recorded(""); known {
				never = wh.Place().State()
			}
		}
		if never != "" {
			po.Outside = func(id string) bool {
				recorded, _ := wh.Place().Recorded(id)
				return !recorded
			}
			po.OutsideNote = "never recorded in " + never
		}
		// A live run carries on from the live runs before it: the species already
		// seen clearly at this camera are named from the first sighting. A replay
		// starts from nothing, so the same file always gives the same answer.
		if mode == "live" && cfg.FirstMin >= 0 {
			regs, err := st.Regulars(src.name, cfg.FirstMin, po.FirstFor)
			if err != nil {
				return po, err
			}
			po.Regulars = regs
			log.Info("species seen clearly here before", "camera", src.name, "species", len(regs))
		}
		// A live run names a species without the owner's yes only from a clear
		// guess (UnconfirmedMin). The answer is read when the bird is named, so a
		// yes given on the page counts at once. A replay leaves the rule off.
		if mode == "live" {
			po.UnconfirmedMin = cfg.UnconfirmedMin
			po.Confirmed = func(id string) bool {
				rows, err := st.Feeder()
				if err != nil {
					log.Warn("the feeder answers could not be read; the bird is treated as confirmed", "error", err)
					return true
				}
				return rows[id].Answer == store.AnswerYes
			}
		}
		return po, nil
	}

	// The months chart goes by the place in use, which the Settings page may
	// change; a replay with a saved counts file has no chart.
	srv.Months = regionMonths(cfg.Places, wh.Chosen, log)

	snk := sink{st, runID}
	var (
		statuses   func() []pipeline.Status // each camera's figures
		finished   <-chan struct{}          // closes when there is nothing more to wait for (set by startCams in a replay)
		endCams    = func() {}              // stops the cameras and lets them finish what they hold
		errs       []error
		startCams  = func() {}
		endViewers = func() {} // ends what listens on the Sound page
		keepDays   func() int  // how long extra pictures are kept, in a live run
		// keepUnnamed is the days for birds that were not named, in a live run.
		keepUnnamed func() int
		keepClips   func() (maxGB float64, days int)
		figures     = func() {} // writes each live camera's figures at the debug level
	)
	if mode == "live" {
		// The box keeps the cameras going by itself: one that is off, or that
		// drops out, is tried again and never ends the run.
		var sup *setup.Setup // made below; the cameras start after it
		clipsOn := func() bool {
			on, _, _ := sup.Clips()
			return on
		}
		// Home Assistant hears of a live run only, and only once it is turned on.
		var bx *box.Box
		hass := homeassistant.New(homeassistant.Options{Store: st, Names: book, DataDir: cfg.Data, Log: log,
			Cameras: func() []homeassistant.Camera { return hassCameras(sup.Cameras(), bx.Health()) }})
		defer hass.Close() // after the cameras, so the visits they close are sent
		// Listening is the live program's alone: a replay stays as it was. The
		// model is loaded when the first sound is there to score. Closed after
		// the cameras, and before the store.
		spec := func(name string) listen.Spec {
			return soundSpec(name, cfg.Models, model.Labels.Edition, cfg.GPU == config.GPUAll, log)
		}
		first := spec(cfg.SoundModel)
		ears := listen.New(listen.Options{Name: first.Name, Dir: first.Dir, Files: first.Files, Shape: first.Shape, Load: first.Load, On: cfg.Sound, Unlikely: wh.Unlikely, Allow: wh.HeardHere, FloorFor: wh.HeardFloor, Save: hassHeard(hass, runID, saveHeard(st, runID)), Keep: keepSound(st, runID), Log: log})
		defer ears.Close()
		endViewers = ears.EndViewers
		bx = box.New(box.Deps{
			Open: func(ctx context.Context, cam config.Camera) (box.Frames, error) {
				rate := cam.FPS
				if *fps > 0 {
					rate = *fps
				}
				address, width := cam.Watched()
				// A camera that is not listened to gives the watcher nowhere to
				// put sound, so ffmpeg is not asked to decode it.
				var heard capture.SoundSink
				if cam.Listens() {
					heard = ears.Shared(cam.Name)
				}
				src, err := capture.Open(ctx, capture.Options{Camera: cam.Name, URL: address, FPS: rate, MaxWidth: width, Windows: cam.Boxes(),
					Transport: cam.Transport, HWAccel: cam.HWAccel, Sound: heard})
				if err != nil {
					return nil, err
				}
				return src, nil
			},
			OpenLarge: func(ctx context.Context, cam config.Camera) (box.Large, error) {
				if cam.LargeURL == "" {
					return nil, nil
				}
				ring, err := hires.OpenRing(ctx, hires.RingOptions{URL: cam.LargeURL, Dir: filepath.Join(cfg.Data, "ring", store.FolderName(cam.Name)), Transport: cam.Transport,
					Sound:   clipsOn,
					Options: hires.Options{Finder: refinder{model}, Log: log.With("camera", cam.Name), RegionTimes: *region}})
				if err != nil {
					return nil, err
				}
				return ring, nil
			},
			Clips: func(cam config.Camera, large box.Large) box.Clips {
				ring, ok := large.(*hires.Ring)
				if !ok {
					return nil
				}
				return clip.Start(clip.Options{
					Cut: ring.Cut,
					Save: func(v core.Visit, path string) error {
						_, err := st.SaveClip(runID, v.ID, path)
						return err
					},
					On:  clipsOn,
					Log: log.With("camera", cam.Name),
				})
			},
			Listen: func(ctx context.Context, cam config.Camera, hide func(string) string) box.Ear {
				// The camera's own stream: its sound is on both, and this one is
				// the lighter. The sound comes from the watcher's ffmpeg, so the
				// stream is opened once.
				return ears.Open(ctx, listen.Camera{Name: cam.Name, URL: cam.URL, Transport: cam.Transport, Shared: ears.Shared(cam.Name)}, hide)
			},
			ListenMic: func(ctx context.Context, mic config.Mic, hide func(string) string) box.Ear {
				// A microphone has a connection of its own: no Shared.
				return ears.Open(ctx, listen.Camera{Name: mic.Name, URL: mic.URL, Transport: mic.Transport, Mic: true}, hide)
			},
			Options:     func(cam config.Camera) (pipeline.Options, error) { return baseOptions(source{name: cam.Name}) },
			LastTrackID: func(camera string) (int64, error) { return st.LastTrackID(runID, camera) },
			Finder:      finder{model},
			Namer:       namer{model, allowed, wh, 5, *noNames},
			Sink:        hassSink{snk, hass},
			Log:         log,
		})
		defer bx.Close()
		statuses, finished, endCams = bx.Status, ctx.Done(), bx.Close
		srv.Health = func() any { return bx.Health() }
		figures = func() { logFigures(log, bx.Health()) }
		// The Settings page changes the cameras, the place and the naming.
		sup = setup.New(setup.Options{Path: *cfgPath, Config: &fromFile, Box: bx, Place: wh, Sound: soundLink{ears, spec, files.soundNote}, Only: *camName, Log: log,
			HomeAssistant: hassLink{hass}, SpeciesInfo: info, LogLevel: &level, ClipStore: st, ClipFolderFlag: flagFolder, ProxyFromFlag: flagProxy})
		naming, srv.Setup, srv.ProxyFrom = sup.Naming, sup, sup.ProxyFrom
		srv.Sound = sup
		areas = sup.CameraAreas
		keepDays, keepUnnamed = sup.KeepPictureDays, sup.KeepUnnamedDays
		keepClips = func() (float64, int) {
			_, maxGB, days := sup.Clips()
			return maxGB, days
		}
		srv.Pictures = keep.NewMeter(st.MediaDir())
		hub := newLive(cfg.Data, sup, bx, log)
		defer hub.Close()
		srv.Live = hub
		startCams = func() {
			bx.Apply(sup.Cameras())
			bx.ApplyMics(sup.Mics())
			hass.Apply(fromFile.MQTT)
			go sup.Watch(ctx)
			background.Go(func() { files.keepSound(backgroundCtx, ears.Status) })
		}
	} else {
		// One pipeline a camera, run once over the recordings.
		type running struct {
			src source
			cam *pipeline.Camera
		}
		var cams []running
		for _, src := range sources {
			po, err := baseOptions(src)
			if err != nil {
				return err
			}
			if len(betterRecs) > 0 {
				files, err := hires.NewFiles(ctx, betterRecs, hires.Options{Finder: refinder{model}, Log: log, RegionTimes: *region})
				if err != nil {
					return err
				}
				po.Better = files
			}
			cams = append(cams, running{src, pipeline.New(po, finder{model}, namer{model, allowed, wh, 5, *noNames}, snk, log)})
		}
		statuses = func() []pipeline.Status {
			out := make([]pipeline.Status, 0, len(cams))
			for _, c := range cams {
				s := c.cam.Status()
				cs := c.src.stats()
				if cs.Dropped > 0 || cs.Restarts > 0 {
					s.Line += fmt.Sprintf(" · %d frames dropped, %d reconnects", cs.Dropped, cs.Restarts)
				}
				out = append(out, s)
			}
			return out
		}
		errs = make([]error, len(cams))
		startCams = func() {
			var wg sync.WaitGroup
			for i, c := range cams {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs[i] = c.cam.Run(ctx, c.src.frames)
					if errs[i] == nil && ctx.Err() == nil {
						errs[i] = c.src.wait()
					}
					if errs[i] != nil {
						stop() // one recording failing ends the run; the others finish what they hold
					}
				}()
			}
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			finished = done
		}
	}
	srv.ActiveRun, srv.Status = runID, func() any { return statuses() }
	if err := serve(); err != nil {
		return err
	}
	defer page.down()  // first of all at the end, while what it shows is still there
	defer endViewers() // the streams of the Sound page end before that

	if mode == "live" {
		go wh.follow(ctx, time.Now, 10*time.Minute, log)
		// Old pictures and clips are cleared only by a live run, never by a replay.
		clearer := &keep.Runner{Store: st, Days: keepDays, Unnamed: keepUnnamed, Clips: keepClips, Meter: srv.Pictures, Log: log}
		defer clearer.Start(ctx)() // stops it, and waits, before the store closes
	}
	startCams()

	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	report := func() {
		figures()
		for _, s := range statuses() {
			log.Info(s.Line, "camera", s.Camera)
			st.SavePerf(runID, s.Camera, time.Now(), s) //nolint:errcheck // figures only
		}
	}
wait:
	for {
		select {
		case <-finished:
			break wait
		case <-tick.C:
			report()
		}
	}
	endCams() // a live run's cameras stop here, closing their open visits
	report()
	if err := st.EndRun(runID, time.Now()); err != nil {
		log.Error("the run's end could not be recorded", "error", err)
	}
	c, err := st.Counts(runID)
	if err == nil {
		log.Info("run finished", "run", runID, "took", time.Since(start).Round(time.Second), "visits", c.Visits, "sightings", c.Tracks, "not counted", c.Loose)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if isReplay && *keepUp && !*noWeb && ctx.Err() == nil {
		log.Info("the recordings are done; the page stays up until this program is stopped")
		<-ctx.Done()
	}
	return nil
}
