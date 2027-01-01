// Package setup is what the Settings pages do: it holds the settings in force,
// writes the settings file, and passes each change on to the running cameras
// and the place naming goes by. It implements web.Setup.
//
// Every change goes one way: load the file, copy, change, save, then apply.
// One writer at a time, and a save that fails changes nothing.
//
// Camera addresses and passwords stay in here and in the settings file. No
// error, log line or view this package gives out holds one.
package setup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/box"
	"lifercam/internal/capture"
	"lifercam/internal/config"
	"lifercam/internal/homeassistant"
	"lifercam/internal/listen"
	"lifercam/internal/pipeline"
	"lifercam/internal/sound"
	"lifercam/internal/web"
)

// Box is the camera supervisor: what box.Box is.
type Box interface {
	Apply(cams []config.Camera)
	// ApplyMics makes the microphones listened to those in mics.
	ApplyMics(mics []config.Mic)
	MicHealth() []box.MicHealth
	Refresh()
	Health() []box.Health
	Status() []pipeline.Status
}

// PlaceInfo is what is known about the place naming goes by.
type PlaceInfo struct {
	Areas       []birdid.PlaceArea // what the pack holds
	PackMissing bool
	CountsFile  bool // a saved counts file is in use
	Species     int  // how many species may be named, 0 when not narrowed
	Month       int
	Follows     bool // the month follows the clock
	Credit      birdid.PlaceCredit
}

// Place is the program's place naming.
type Place interface {
	// Prepare loads a place ("", "" for somewhere else) without using it yet;
	// commit starts naming by it. When it fails nothing has changed.
	Prepare(country, state string) (commit func(), err error)
	Info() PlaceInfo
}

// Sound is the program's listening: what listen.Hub is.
type Sound interface {
	SetOn(on bool)
	// SetModel changes the model listened with, by its soundModel word.
	SetModel(name string)
	Status() listen.Status
	// SetFilters replaces the sound filter of every source, by name.
	SetFilters(map[string]config.SoundFilter)
	// Watch gives a source's sound to a person listening on the page.
	Watch(ctx context.Context, cam listen.Camera) (io.ReadCloser, error)
	// Recent is what was heard on a source lately.
	Recent(name string) []sound.Run
}

// Prober looks at a camera without starting to watch it.
type Prober interface {
	Look(ctx context.Context, address, transport string) (capture.Seen, error)
	Still(ctx context.Context, address, transport string) ([]byte, error)
}

type ffmpegProber struct{}

func (ffmpegProber) Look(ctx context.Context, address, transport string) (capture.Seen, error) {
	return capture.Look(ctx, address, transport)
}

func (ffmpegProber) Still(ctx context.Context, address, transport string) ([]byte, error) {
	return capture.Still(ctx, address, transport)
}

// HomeAssistant is the link to Home Assistant: what homeassistant.Bridge is,
// with Test beside it.
type HomeAssistant interface {
	// Apply takes the settings in force; it never waits.
	Apply(config.MQTT)
	Status() homeassistant.Status
	// Test tries to connect with these settings. The error is a plain sentence.
	Test(ctx context.Context, cfg config.MQTT) error
	// TestAlert sends one test event. The error is a plain sentence.
	TestAlert(ctx context.Context) error
}

// ClipStore is where clips are saved: what store.Store is.
type ClipStore interface {
	// SetClipFolder sets where new clips go, "" for the data folder.
	SetClipFolder(dir string)
	// CheckClipFolder says in a plain sentence why dir will not do.
	CheckClipFolder(dir string) error
}

// Options are what New needs.
type Options struct {
	// Path is the settings file the program was started with.
	Path string
	// Config is the settings as loaded from it, without command line overrides.
	Config *config.Config
	Box    Box
	Place  Place
	Prober Prober // ffprobe and ffmpeg when nil
	// SoundDevices lists this computer's capture devices; /proc, /sys and
	// /dev are read when nil.
	SoundDevices func() []web.SoundDevice
	// HomeAssistant is told of the settings for it; may be nil.
	HomeAssistant HomeAssistant
	// Sound is the listening for birds; nil in a box that does not listen.
	Sound Sound
	// ClipStore is told the clip folder; may be nil.
	ClipStore ClipStore
	// ClipFolderFlag is the folder of -clip-folder, which holds in place of
	// the setting; "" when the program was started without it.
	ClipFolderFlag string
	// ProxyFromFlag is the address of -proxy-from, which holds in place of the
	// setting; "" when the program was started without it.
	ProxyFromFlag string
	// SpeciesInfo is what fetches about the birds; may be nil.
	SpeciesInfo SpeciesInfo
	// Only, when set, is the one camera this copy watches (-camera).
	Only string
	Log  *slog.Logger
	Now  func() time.Time
	// LogLevel is what Log goes by; the log setting changes it. May be nil.
	LogLevel *slog.LevelVar
}

type naming struct{ nameMin, gap float64 }

// Setup implements web.Setup.
type Setup struct {
	o     Options
	start time.Time

	// writer makes one change at a time and is held while it is applied, which
	// can take as long as a camera takes to stop.
	writer sync.Mutex
	// mu guards what follows and is never held while waiting on anything.
	mu     sync.Mutex
	cfg    config.Config
	only   string
	drafts map[string]*draft
	// tested is what the last Test of the broker was given, so that its password
	// need not be typed again for Save.
	tested *testedBroker

	// naming is read by cameras as they start, which happens while a change is
	// being applied, so it takes no lock.
	naming atomic.Pointer[naming]

	load loadFigures
}

var _ web.Setup = (*Setup)(nil)

// New makes the setup. It starts no camera: the caller gives Box the cameras
// of Cameras when it is ready.
func New(o Options) *Setup {
	if o.Prober == nil {
		o.Prober = ffmpegProber{}
	}
	if o.SoundDevices == nil {
		o.SoundDevices = soundDevices
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Setup{o: o, start: o.Now(), only: o.Only, drafts: map[string]*draft{}}
	s.use(clone(o.Config))
	s.load.begin(s.start)
	return s
}

func clone(c *config.Config) *config.Config {
	out := *c
	out.Cameras = slices.Clone(c.Cameras)
	out.Mics = slices.Clone(c.Mics)
	out.Hosts = slices.Clone(c.Hosts)
	return &out
}

// use makes c the settings in memory.
func (s *Setup) use(c *config.Config) {
	s.mu.Lock()
	s.cfg = *c
	s.mu.Unlock()
	s.naming.Store(&naming{c.NameMin, c.VisitGapSeconds})
	if s.o.Sound != nil {
		s.o.Sound.SetFilters(soundFilters(c))
	}
	if s.o.ClipStore != nil {
		s.o.ClipStore.SetClipFolder(s.clipFolder(c))
	}
	if s.o.LogLevel != nil {
		s.o.LogLevel.Set(config.SlogLevel(c.LogLevel))
	}
}

func (s *Setup) current() *config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(&s.cfg)
}

// Naming is the naming bar and the longest gap within a visit, in seconds. It
// never waits, so a camera may ask while a change is being applied.
func (s *Setup) Naming() (nameMin, visitGapSeconds float64) {
	n := s.naming.Load()
	return n.nameMin, n.gap
}

// NameMin is the naming bar.
func (s *Setup) NameMin() float64 { return s.naming.Load().nameMin }

// Cameras are the cameras this copy is to watch.
func (s *Setup) Cameras() []config.Camera {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.only == "" {
		return slices.Clone(s.cfg.Cameras)
	}
	var out []config.Camera
	for _, c := range s.cfg.Cameras {
		if c.Name == s.only {
			out = append(out, c)
		}
	}
	return out
}

// HasCamera says whether the settings name any camera.
func (s *Setup) HasCamera() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cfg.Cameras) > 0
}

var (
	errRead = errors.New("The settings file could not be read, so nothing was changed. Look at the file, or restore an earlier copy of it.")
	errSave = errors.New("The settings file could not be saved, so nothing was changed. Check that the disk has room and that LiferCam may write to it.")
)

// change loads the settings file, lets f change a copy and saves it. The
// caller holds writer. When f or the save fails nothing is changed.
func (s *Setup) change(f func(c *config.Config) error) (*config.Config, error) {
	var c *config.Config
	if _, err := os.Stat(config.Expand(s.path())); errors.Is(err, fs.ErrNotExist) {
		c = s.current() // not written yet, or taken away: keep what is in force
	} else {
		var err error
		if c, err = config.Load(s.o.Path, false); err != nil {
			s.o.Log.Warn("the settings file could not be read; nothing was changed", "error", err)
			return nil, errRead
		}
	}
	if err := f(c); err != nil {
		return nil, err
	}
	c.Defaults()
	if err := config.Save(s.o.Path, c); err != nil {
		s.o.Log.Error("the settings file could not be saved; nothing was changed", "error", err)
		return nil, errSave
	}
	return c, nil
}

func (s *Setup) path() string {
	if s.o.Path == "" {
		return config.DefaultPath
	}
	return s.o.Path
}

// ---- naming ----

var (
	sureChoices = []float64{0.5, 0.6, 0.7, 0.8, 0.9}
	gapChoices  = []float64{30, 60, 120}
)

// SetNaming saves the naming bar and the visit gap, and starts the cameras
// again so they are used.
func (s *Setup) SetNaming(nameMin, gap float64) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	was := *s.naming.Load()
	// A value written in the file by hand may be kept.
	if !(slices.Contains(sureChoices, nameMin) || nameMin == was.nameMin) || !(slices.Contains(gapChoices, gap) || gap == was.gap) {
		return errors.New("That is not a choice LiferCam knows.")
	}
	c, err := s.change(func(c *config.Config) error {
		c.NameMin, c.VisitGapSeconds = nameMin, gap
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("the naming settings were saved", "nameMin", nameMin, "visitGapSeconds", gap)
	if (naming{nameMin, gap}) != was {
		s.o.Box.Apply(s.Cameras())
		s.o.Box.Refresh()
	}
	return nil
}

// ---- keeping ----

// KeepPictureDays is how long extra pictures are kept now, 0 for ever.
func (s *Setup) KeepPictureDays() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.KeepPictureDays
}

// KeepUnnamedDays is how long pictures of birds that were not named are kept
// now, 0 when they go as other pictures do.
func (s *Setup) KeepUnnamedDays() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.KeepUnnamedDays
}

// SetKeeping saves how many days extra pictures are kept, 0 for ever, and how
// many those of birds that were not named are, 0 for no rule of their own. The
// cameras are not touched.
func (s *Setup) SetKeeping(days, unnamed int) error {
	if days < 0 || days > config.MaxKeepPictureDays || unnamed < 0 || unnamed > config.MaxKeepUnnamedDays {
		return errors.New("That is not a number of days LiferCam can use.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.KeepPictureDays, c.KeepUnnamedDays = days, unnamed
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("how long to keep pictures was saved", "keepPictureDays", days, "keepUnnamedDays", unnamed)
	return nil
}

// Clips is the clip settings in force: whether a clip of each visit is saved,
// the most gigabytes clips may take and how many days they are kept (0: no
// limit by age).
func (s *Setup) Clips() (on bool, maxGB float64, days int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Clips, s.cfg.ClipMaxGB, s.cfg.KeepClipDays
}

// clipFolder is the clip folder in force under the settings c.
func (s *Setup) clipFolder(c *config.Config) string {
	if s.o.ClipFolderFlag != "" {
		return s.o.ClipFolderFlag
	}
	return c.ClipFolder
}

// SetClips saves the clip settings. folder is the folder for clips, "" for the
// data folder, or nil to leave it as it is; a new one must be there and be
// writable. The cameras are not started again; the copy of each large stream
// is, by itself, when clips are turned on or off.
func (s *Setup) SetClips(on bool, maxGB float64, days int, folder *string) error {
	// Written this way round, "not a number" is refused too.
	if !(maxGB >= config.MinClipMaxGB && maxGB <= config.MaxClipMaxGB) {
		return errors.New("That is not an amount of room LiferCam can use.")
	}
	if days < 0 || days > config.MaxKeepClipDays {
		return errors.New("That is not a number of days LiferCam can use.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	dir := ""
	if s.o.ClipFolderFlag != "" {
		folder = nil // the command line has the say
	}
	if folder != nil {
		if dir = strings.TrimSpace(*folder); dir != "" {
			dir = filepath.Clean(config.Expand(dir))
			if !filepath.IsAbs(dir) {
				return errors.New("Write the folder's whole path, starting with /.")
			}
			// One that is in use and away must not stop the other settings
			// from being saved.
			if dir != s.current().ClipFolder && s.o.ClipStore != nil {
				if err := s.o.ClipStore.CheckClipFolder(dir); err != nil {
					return err
				}
			}
		}
	}
	c, err := s.change(func(c *config.Config) error {
		c.Clips, c.ClipMaxGB, c.KeepClipDays = on, maxGB, days
		if folder != nil {
			c.ClipFolder = dir
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("the clip settings were saved", "clips", on, "clipMaxGB", maxGB, "keepClipDays", days, "clipFolder", s.clipFolder(c))
	return nil
}

// ---- the trusted proxy ----

// proxyFrom is the proxy's address in force under the settings c.
func (s *Setup) proxyFrom(c *config.Config) string {
	if s.o.ProxyFromFlag != "" {
		return s.o.ProxyFromFlag
	}
	return c.ProxyFrom
}

// ProxyFrom is the address whose requests the page takes as the Home Assistant
// proxy's, the zero address for none. The page asks on each request.
func (s *Setup) ProxyFrom() netip.Addr {
	s.mu.Lock()
	c := s.cfg
	s.mu.Unlock()
	a, _ := config.ParseProxyFrom(s.proxyFrom(&c)) // checked when read and saved
	return a
}

// ---- listening ----

// SetSound saves whether to listen for birds, and starts or stops at once. The
// cameras are not started again.
func (s *Setup) SetSound(on bool) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.Sound = on
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	if s.o.Sound != nil {
		s.o.Sound.SetOn(on)
	}
	s.o.Log.Info("the sound setting was saved", "sound", on)
	return nil
}

// SetSoundModel saves which model names the birds heard, and goes by it at
// once. The cameras are not started again.
func (s *Setup) SetSoundModel(name string) error {
	if !config.ValidSoundModel(name) {
		return errors.New("That is not a choice LiferCam knows.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.SoundModel = name
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	if s.o.Sound != nil {
		s.o.Sound.SetModel(name)
	}
	s.o.Log.Info("the sound model setting was saved", "soundModel", name)
	return nil
}

// ---- the log ----

// SetLogLevel saves how much the program writes in its log and goes by it at
// once.
func (s *Setup) SetLogLevel(level string) error {
	if !config.ValidLogLevel(level) {
		return errors.New("That is not a choice LiferCam knows.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		c.LogLevel = level
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	// A warning, so that it is written whatever the choice.
	s.o.Log.Warn("the log setting was saved", "logLevel", level)
	return nil
}

// ---- the place ----

// SetPlace saves where the feeder is and starts naming by it.
func (s *Setup) SetPlace(country, state string) error {
	if state != "" && !strings.HasPrefix(state, country+"-") {
		return errors.New("That is not a place LiferCam knows.")
	}
	s.writer.Lock()
	defer s.writer.Unlock()
	commit, err := s.o.Place.Prepare(country, state)
	if err != nil {
		s.o.Log.Warn("the place could not be loaded; nothing was changed", "country", country, "state", state, "error", err)
		switch {
		case errors.Is(err, birdid.ErrNotInPack):
			return errors.New("The bird lists have nothing for that place this month, so nothing was changed. Choose another.")
		case errors.Is(err, fs.ErrNotExist):
			return errors.New("The file of bird lists (places.pack) is missing from the models folder, so nothing was changed.")
		}
		return errors.New("The bird lists for that place could not be read, so nothing was changed.")
	}
	c, err := s.change(func(c *config.Config) error {
		// A saved counts file would be used instead of the choice made here.
		c.Country, c.State, c.Counts = country, state, ""
		return nil
	})
	if err != nil {
		return err
	}
	commit()
	s.use(c)
	s.o.Log.Info("the place was saved", "country", country, "state", state)
	// The cameras start again for the rule about birds never recorded there.
	s.o.Box.Apply(s.Cameras())
	s.o.Box.Refresh()
	return nil
}

// ---- cameras ----

// Remove takes a camera out of the settings and stops it. Nothing it saw is
// deleted.
func (s *Setup) Remove(name string) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		i := indexOf(c.Cameras, name)
		if i < 0 {
			return errors.New("That camera is not in the settings any more.")
		}
		c.Cameras = slices.Delete(c.Cameras, i, i+1)
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a camera was taken out of the settings", "camera", name)
	s.o.Box.Apply(s.Cameras())
	return nil
}

func indexOf(cams []config.Camera, name string) int {
	return slices.IndexFunc(cams, func(c config.Camera) bool { return c.Name == name })
}
