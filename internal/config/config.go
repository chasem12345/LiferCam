// Package config reads LiferCam's settings file.
//
// The file lives outside the repo (on the bench: ~/lifercam/config/lifercam.json)
// because it holds camera addresses with their passwords.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"lifercam/internal/core"
)

// Camera is one camera to watch.
type Camera struct {
	Name string `json:"name"`
	// URL is the camera's RTSP address, password included. It is never logged.
	URL string `json:"url"`
	// LargeURL, when set, is the same camera's large stream. URL is then its
	// small stream: birds are found and followed on the small one, and their
	// pictures are taken from the large one, which is kept on disk for a few
	// minutes without being decoded. It is never logged either.
	LargeURL string `json:"largeUrl"`
	// FPS is how many frames a second are looked at (default 5).
	FPS float64 `json:"fps"`
	// MaxWidth shrinks the full frame to this width when above zero.
	MaxWidth int `json:"maxWidth"`
	// Transport is "tcp" (default) or "udp".
	Transport string `json:"transport"`
	// HWAccel is passed to ffmpeg as -hwaccel when set (for example "cuda").
	HWAccel string `json:"hwaccel"`
	// Brand is which make the camera was added as on the Settings page, so that
	// changing it offers the same choice. "" for a camera written by hand.
	Brand string `json:"brand,omitempty"`
	// Areas are the named parts of the picture (areas.go).
	Areas Areas `json:"areas,omitempty"`
	// Window is the part of the picture birds are looked for in (window.go);
	// the zero value is the whole picture.
	Window core.Window `json:"window,omitzero"`
	// Windows is used in place of Window when there are two or more. Read and
	// set both through Boxes and SetBoxes.
	Windows Windows `json:"windows,omitempty"`
	// WholePicture says the owner chose to look at the whole picture, so the
	// pages do not suggest drawing a box. SetBoxes with a box clears it.
	WholePicture bool `json:"wholePicture,omitzero"`
	// Deaf says the camera's sound is not listened to ("listen": false;
	// mics.go).
	Deaf Deaf `json:"listen,omitempty"`
	// Filter cleans up the camera's sound before it is listened to
	// (soundfilter.go); the zero value is all off.
	Filter SoundFilter `json:"soundFilter,omitzero"`
}

// Config is the whole settings file. Paths may start with "~/".
type Config struct {
	Data    string `json:"data"`    // database and pictures
	Models  string `json:"models"`  // bird finder and namer files
	Names   string `json:"names"`   // bird_names_<edition>.json
	Species string `json:"species"` // the species that may be named here; "" = all
	// Counts is a saved region-counts answer from LiferList (the species
	// recorded in a country around a month, and how often); "" = none. It masks
	// the naming like Species does and also weights it. If both are set a species
	// must be on both lists.
	Counts string `json:"counts"`
	// Country and State say where the feeder is ("US" and "US-OK"; State may be
	// empty). With a country, naming is narrowed and weighted from the place
	// pack, and the month follows the clock. Counts, when set, is used instead.
	Country string `json:"country"`
	State   string `json:"state"`
	// Places is the place pack file (default: places.pack in the models folder).
	Places string `json:"places"`
	// Location is the feeder's exact latitude and longitude, optional
	// (location.go).
	Location
	Listen string `json:"listen"` // address of the local page
	// Hosts are names the page may be opened by ("birdbox.lan"), next to IP
	// addresses, localhost and the computer's own name, which always work.
	Hosts []string `json:"hosts"`
	// ProxyFrom is the IP address of the Home Assistant machine when its
	// LiferCam Proxy app shows this page ("" = none; proxy.go).
	ProxyFrom string `json:"proxyFrom,omitempty"`
	// Threads is how many CPU threads one model run may use; 0 picks a default.
	Threads int      `json:"threads"`
	Cameras []Camera `json:"cameras"`
	// Mics are microphones without a picture (mics.go). Their names and the
	// cameras' are all different: what is heard is saved by name.
	Mics []Mic `json:"mics,omitempty"`

	// GPU says which models run on an NVIDIA graphics card: "off" (the
	// default, also ""), "finder" or "all" (gpu.go).
	GPU string `json:"gpu,omitempty"`

	// VisitGapSeconds is the longest gap between two sightings of a species
	// that still counts as the same visit (default 30).
	VisitGapSeconds float64 `json:"visitGapSeconds"`
	// NameMin is the probability from which a species is named (default 0.50);
	// CouldBeMin the one from which it is shown as "could be" (default 0.25).
	NameMin    float64 `json:"nameMin"`
	CouldBeMin float64 `json:"couldBeMin"`
	// FirstMin and FirstSeconds: a species is named at a camera only after one
	// sighting of it that lasted FirstSeconds or longer with a probability of
	// FirstMin or more (defaults 0.70 and 2). Until then its sightings stay
	// unnamed. A negative FirstMin turns the rule off.
	FirstMin     float64 `json:"firstMin"`
	FirstSeconds float64 `json:"firstSeconds"`
	// UnconfirmedMin: a species the owner has not said yes to on Check is
	// named only from this probability, on every sighting (default 0.90). A
	// negative value turns the rule off.
	UnconfirmedMin float64 `json:"unconfirmedMin,omitempty"`

	// KeepPictureDays is how many days a picture is kept when it is not a
	// visit's best one; 0 (when the file leaves it out) keeps everything. A new
	// install starts with NewKeepPictureDays.
	KeepPictureDays int `json:"keepPictureDays"`

	// KeepUnnamedDays is how many days every picture, the best one too, and the
	// clip of a bird that was not named are kept; 0 (when the file leaves it out)
	// is no rule of its own. A new install starts with NewKeepUnnamedDays.
	KeepUnnamedDays int `json:"keepUnnamedDays"`

	// Clips saves a short video clip of each visit, cut from the camera's large
	// stream (off when the file leaves it out; on for a new install). ClipMaxGB
	// is the most room all clips may
	// take (default 20, from 1 to 2000), and KeepClipDays how many days a clip
	// is kept (0, the default: no limit by age).
	Clips        bool    `json:"clips"`
	ClipMaxGB    float64 `json:"clipMaxGB"`
	KeepClipDays int     `json:"keepClipDays"`
	// ClipFolder is where new clips are saved: a whole path to a folder that
	// is already there, such as a mounted drive or share; "" keeps them in the
	// data folder with the pictures.
	ClipFolder string `json:"clipFolder,omitempty"`

	// LogLevel is how much the program writes in its log: "info" (the default),
	// "debug" or "warn" (log.go).
	LogLevel string `json:"logLevel"`

	// MQTT is the link to Home Assistant (off unless turned on).
	MQTT MQTT `json:"mqtt"`

	// Sound listens to each camera for birds while the program watches it (on
	// unless turned off). It needs the sound model's files in the sound folder
	// of the models folder. Load sets true when the file does not say.
	Sound bool `json:"sound"`

	// SoundModel is which model names the birds heard: "perch" (the default,
	// Perch 2.0, files in the sound folder of the models folder) or "birdnet3"
	// (files in the sound-birdnet3 folder; docs/sound.md).
	SoundModel string `json:"soundModel"`

	// FetchModels downloads the model files that are missing (on unless turned
	// off; internal/models). Load sets true when the file does not say.
	FetchModels bool `json:"fetchModels"`

	// SpeciesInfo fetches a short text and reference photos about a species the
	// first time its page is opened (on unless turned off). Load sets true when
	// the file does not say.
	SpeciesInfo bool `json:"speciesInfo"`
}

// MaxKeepPictureDays is the largest number of days that can be set.
const MaxKeepPictureDays = 3650

// MaxKeepUnnamedDays is the largest number of days for birds that were not
// named.
const MaxKeepUnnamedDays = 3650

// The settings of clips: the room they may take, and the most days.
const (
	DefaultClipMaxGB = 20
	MinClipMaxGB     = 1
	MaxClipMaxGB     = 2000
	MaxKeepClipDays  = 3650
)

// What a new install starts with, where a settings file that leaves the key out
// means something else (keep everything, no clips). They are written into the
// file the first time Settings saves, so the owner sees and can change them.
const (
	NewKeepPictureDays = 14
	NewKeepUnnamedDays = 7
	NewClips           = true
)

// newInstall sets what only an install with no settings file yet starts with.
// A file that exists is never given these: leaving a key out of it still means
// keep everything and no clips, so nothing an owner has is cleared unasked.
func (c *Config) newInstall() {
	c.KeepPictureDays, c.KeepUnnamedDays, c.Clips = NewKeepPictureDays, NewKeepUnnamedDays, NewClips
}

// DefaultPath is where the settings file is looked for when none is given.
const DefaultPath = "~/lifercam/config/lifercam.json"

// Expand turns a leading "~/" into the home folder.
func Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return p
}

// Defaults fills what the file left out and expands the paths.
func (c *Config) Defaults() {
	def := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
		*p = Expand(*p)
	}
	if c.SoundModel == "" {
		c.SoundModel = SoundPerch
	}
	def(&c.Data, "~/lifercam/data")
	def(&c.Models, "~/lifercam/models")
	def(&c.Names, "~/lifercam/config/bird_names_v2026.json")
	if c.Species != "" {
		c.Species = Expand(c.Species)
	}
	if c.Counts != "" {
		c.Counts = Expand(c.Counts)
	}
	c.Country = strings.ToUpper(strings.TrimSpace(c.Country))
	c.State = strings.ToUpper(strings.TrimSpace(c.State))
	if c.Places == "" {
		c.Places = filepath.Join(c.Models, "places.pack")
	}
	c.Places = Expand(c.Places)
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8090"
	}
	if c.VisitGapSeconds <= 0 {
		c.VisitGapSeconds = 30
	}
	if c.NameMin <= 0 {
		c.NameMin = 0.50
	}
	if c.CouldBeMin <= 0 {
		c.CouldBeMin = 0.25
	}
	if c.FirstMin == 0 {
		c.FirstMin = 0.70
	}
	if c.FirstSeconds <= 0 {
		c.FirstSeconds = 2
	}
	if c.ClipMaxGB == 0 {
		c.ClipMaxGB = DefaultClipMaxGB
	}
	if c.ClipFolder != "" {
		c.ClipFolder = filepath.Clean(Expand(c.ClipFolder))
	}
	if c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel)); c.LogLevel == "" {
		c.LogLevel = LogInfo
	}
	c.GPU = strings.ToLower(strings.TrimSpace(c.GPU))
	c.MQTT.Fill()
	for i := range c.Cameras {
		if c.Cameras[i].FPS <= 0 {
			c.Cameras[i].FPS = 5
		}
		if c.Cameras[i].Transport == "" {
			c.Cameras[i].Transport = "tcp"
		}
	}
	for i := range c.Mics {
		if _, usb := c.Mics[i].Device(); !usb && c.Mics[i].Transport == "" {
			c.Mics[i].Transport = "tcp"
		}
	}
}

// Load reads the settings file at path ("" means DefaultPath). A missing file
// is not an error when missingOK is set: the defaults are returned, with no
// cameras.
func Load(path string, missingOK bool) (*Config, error) {
	if path == "" {
		path = DefaultPath
	}
	path = Expand(path)
	c := &Config{Sound: true, SpeciesInfo: true, FetchModels: true}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && missingOK:
		c.newInstall()
	case err != nil:
		return nil, fmt.Errorf("the settings file %s cannot be read: %w", path, err)
	default:
		if err := json.Unmarshal(raw, c); err != nil {
			// The text of a JSON error can quote the file, and the file holds
			// passwords: say where, not what.
			var se *json.SyntaxError
			if errors.As(err, &se) {
				return nil, fmt.Errorf("the settings file %s is not valid JSON near byte %d", path, se.Offset)
			}
			return nil, fmt.Errorf("the settings file %s does not have the expected shape", path)
		}
	}
	c.Defaults()
	switch {
	case c.KeepPictureDays < 0 || c.KeepPictureDays > MaxKeepPictureDays:
		return nil, fmt.Errorf("the settings file %s: keepPictureDays must be from 0 to %d", path, MaxKeepPictureDays)
	case c.KeepUnnamedDays < 0 || c.KeepUnnamedDays > MaxKeepUnnamedDays:
		return nil, fmt.Errorf("the settings file %s: keepUnnamedDays must be from 0 to %d", path, MaxKeepUnnamedDays)
	case c.ClipMaxGB < MinClipMaxGB || c.ClipMaxGB > MaxClipMaxGB:
		return nil, fmt.Errorf("the settings file %s: clipMaxGB must be from %d to %d", path, MinClipMaxGB, MaxClipMaxGB)
	case c.ClipFolder != "" && !filepath.IsAbs(c.ClipFolder):
		return nil, fmt.Errorf("the settings file %s: clipFolder must be a whole path, starting with /", path)
	case c.KeepClipDays < 0 || c.KeepClipDays > MaxKeepClipDays:
		return nil, fmt.Errorf("the settings file %s: keepClipDays must be from 0 to %d", path, MaxKeepClipDays)
	case !ValidLogLevel(c.LogLevel):
		return nil, fmt.Errorf("the settings file %s: logLevel must be info, debug or warn", path)
	case !ValidSoundModel(c.SoundModel):
		return nil, fmt.Errorf("the settings file %s: soundModel must be perch or birdnet3", path)
	case !ValidGPU(c.GPU):
		return nil, fmt.Errorf("the settings file %s: gpu must be off, finder or all", path)
	case c.State != "" && c.Country == "":
		return nil, fmt.Errorf("the settings file %s has a state but no country", path)
	case c.State != "" && !strings.HasPrefix(c.State, c.Country+"-"):
		return nil, fmt.Errorf("the settings file %s: the state must be written with its country, like US-OK", path)
	}
	if err := c.Location.Check(); err != nil {
		return nil, fmt.Errorf("the settings file %s, latitude and longitude: %w", path, err)
	}
	if err := c.MQTT.Check(); err != nil {
		return nil, fmt.Errorf("the settings file %s, under mqtt: %w", path, err)
	}
	if _, err := ParseProxyFrom(c.ProxyFrom); err != nil {
		return nil, fmt.Errorf("the settings file %s: proxyFrom must be one IP address", path)
	}
	seen := map[string]bool{}
	for i, cam := range c.Cameras {
		if cam.Name == "" {
			return nil, fmt.Errorf("the settings file %s has a camera with no name", path)
		}
		if seen[cam.Name] {
			return nil, fmt.Errorf("the settings file %s names the camera %q twice", path, cam.Name)
		}
		seen[cam.Name] = true
		if err := cam.Filter.Check(); err != nil {
			return nil, fmt.Errorf("the settings file %s, under the soundFilter of camera %q: %w", path, cam.Name, err)
		}
		if _, err := CheckAreas(cam.Areas.List()); err != nil {
			return nil, fmt.Errorf("the settings file %s, under the areas of camera %q: %w", path, cam.Name, err)
		}
		w, err := CheckWindow(cam.Window)
		if err != nil {
			return nil, fmt.Errorf("the settings file %s, under the window of camera %q: %w", path, cam.Name, err)
		}
		c.Cameras[i].Window = w
		if cam.Windows == "" {
			continue
		}
		// Guessing which of the two was meant could lose a box at the next save.
		if !w.Whole() {
			return nil, fmt.Errorf("the settings file %s: camera %q has both \"window\" and \"windows\". Keep only one of them.", path, cam.Name)
		}
		if err := c.Cameras[i].SetBoxes(cam.Windows.List()); err != nil {
			return nil, fmt.Errorf("the settings file %s, under the windows of camera %q: %w", path, cam.Name, err)
		}
	}
	// A microphone's address is never quoted: it may hold a password.
	for i, mic := range c.Mics {
		if mic.Name == "" {
			return nil, fmt.Errorf("the settings file %s has a microphone with no name", path)
		}
		if err := mic.Filter.Check(); err != nil {
			return nil, fmt.Errorf("the settings file %s, under the soundFilter of microphone %q: %w", path, mic.Name, err)
		}
		taken := func(name string) bool { return strings.EqualFold(name, mic.Name) }
		if slices.ContainsFunc(c.Cameras, func(cam Camera) bool { return taken(cam.Name) }) ||
			slices.ContainsFunc(c.Mics[:i], func(m Mic) bool { return taken(m.Name) }) {
			return nil, fmt.Errorf("the settings file %s uses the name %q twice: every camera and microphone needs a name of its own", path, mic.Name)
		}
		if device, usb := mic.Device(); mic.URL == "" || (usb && device == "") {
			return nil, fmt.Errorf("the settings file %s: the microphone %q has no address", path, mic.Name)
		}
	}
	return c, nil
}

// Camera returns the camera called name.
func (c *Config) Camera(name string) (Camera, bool) {
	for _, cam := range c.Cameras {
		if cam.Name == name {
			return cam, true
		}
	}
	return Camera{}, false
}

// Save writes the settings file at path ("" means DefaultPath) so that Load
// reads back what was given. The file is written whole to a temporary file in
// the same folder, flushed to disk and then renamed over the old one, so a
// crash or a full disk leaves either the old file or the new one, never half
// of one. It is readable by its owner only: it holds camera passwords. Paths
// are written as they stand (expanded, if they were).
//
// The errors name the file and what failed, and never quote what was being
// written.
func Save(path string, c *Config) error {
	if c == nil {
		return errors.New("there are no settings to save")
	}
	if path == "" {
		path = DefaultPath
	}
	path = Expand(path)
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return errors.New("the settings could not be written out as JSON")
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the folder %s for the settings file cannot be made: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".lifercam-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("the settings file %s cannot be written: %w", path, err)
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("the settings file %s cannot be made private: %w", path, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		return fmt.Errorf("the settings file %s cannot be written: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("the settings file %s cannot be flushed to disk: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("the settings file %s cannot be written: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("the settings file %s cannot be replaced: %w", path, err)
	}
	done = true
	return nil
}
