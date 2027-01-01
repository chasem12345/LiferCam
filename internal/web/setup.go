package web

// The Settings pages: where the feeder is, how sure a name must be, and adding,
// changing and removing cameras. The work is done behind Setup, so this package
// knows nothing of ffmpeg, the camera supervisor or the settings file.
//
// A camera's password goes one way only: from the browser to the box. Nothing
// here has a field to carry it back.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/keep"
)

// Setup is what the Settings pages call. A copy that only shows earlier days
// has none. Every error it returns is plain words fit for the page: none holds
// an address, a password or any text from the settings file.
type Setup interface {
	Overview() Overview
	HasCamera() bool
	// NameMin is the probability from which a bird is named now.
	NameMin() float64
	SetPlace(country, state string) error
	SetNaming(nameMin, visitGapSeconds float64) error
	// SetKeeping sets how many days pictures that are not a visit's best are
	// kept (0: for ever), and how many those of birds that were not named are
	// (0: the same as other pictures).
	SetKeeping(days, unnamed int) error
	// SetClips sets whether a video clip of each visit is saved, the most
	// gigabytes clips may take, the days they are kept (0: no limit) and the
	// folder for them ("" the data folder, nil to leave it).
	SetClips(on bool, maxGB float64, days int, folder *string) error
	// SetHomeAssistant saves the Home Assistant settings; they apply at once.
	SetHomeAssistant(in HomeAssistantInput) error
	// TestHomeAssistant tries to connect with what was typed and says in plain
	// words what happened. token stands for what was typed, so that Save need
	// not be given the password again. err is for settings that cannot be tried.
	TestHomeAssistant(ctx context.Context, in HomeAssistantInput) (line, token string, err error)
	// TestAlert sends one test event to Home Assistant, marked as a test.
	// The error is a plain sentence.
	TestAlert(ctx context.Context) error
	// SetSound sets whether the cameras are listened to for birds.
	SetSound(on bool) error
	// SetSoundModel sets which model names the birds heard ("perch" or
	// "birdnet3").
	SetSoundModel(name string) error
	// SetSpeciesInfo sets whether a text and photos about a species are fetched.
	SetSpeciesInfo(on bool) error
	// SetLogLevel sets how much the program writes in its log ("info", "debug"
	// or "warn"), at once.
	SetLogLevel(level string) error

	// Form is what the camera page shows: for adding (name "") or changing the
	// camera called name, or for a draft that was tested (token).
	Form(name, token string) (CameraForm, error)
	// Test looks at the camera and keeps what was typed and what was found as a
	// draft, returning the token that stands for it.
	Test(ctx context.Context, in CameraInput) (token string)
	// Save adds or changes the tested camera. When it cannot, ok is false and
	// token stands for a draft that says why.
	Save(in CameraInput) (token string, ok bool)
	// Still is the picture taken by a test.
	Still(token string) (jpeg []byte, ok bool)
	Remove(name string) error
	// SetCameraListen sets whether one camera's sound is listened to.
	SetCameraListen(name string, on bool) error
	// MicForm is what the microphone page shows: for adding (name "") or
	// changing the microphone called name.
	MicForm(name string) (MicForm, error)
	// SaveMic adds or changes a microphone.
	SaveMic(in MicInput) error
	RemoveMic(name string) error
	// CameraAreas are the named areas of a camera's picture; SetAreas saves
	// them without starting the camera again.
	CameraAreas(name string) []core.Area
	SetAreas(name string, list []core.Area) error
	// CameraWindows are the parts of a camera's picture birds are looked for
	// in, none for all of it; SetWindows saves them and starts the camera again
	// when they changed.
	CameraWindows(name string) []core.Window
	SetWindows(name string, list []core.Window) error
	// CameraHasLarge says whether a camera has a large stream to cut boxes from.
	CameraHasLarge(name string) bool
	// Unboxed names the cameras that look at the whole picture without the owner
	// having chosen that; KeepWholePicture notes that the owner has.
	Unboxed() []string
	KeepWholePicture(name string) error
}

// ErrNoCamera is returned by Form for a camera that is not in the settings.
var ErrNoCamera = errors.New("there is no camera of that name")

// CameraInput is what the camera form sends.
type CameraInput struct {
	Original string // the name of the camera being changed, "" when adding
	Token    string // the draft this form came from, "" for none
	Name     string
	Brand    string
	Address  string // host or IP, with an optional port
	User     string
	Password string
	SmallURL string // "other": the stream to watch
	LargeURL string // "other": the large stream
}

// CameraForm is the camera page. It has no password field on purpose.
type CameraForm struct {
	Original, Name, Brand   string
	Address, User           string
	SmallURL, LargeURL      string
	HasPassword             bool // a password is held; an empty box keeps it
	Listen                  bool // the camera's sound is listened to
	KeepSmall, KeepLarge    bool // the saved address is not shown; an empty box keeps it
	Token, Problem, Missing string
	Result                  *TestResult
}

// TestResult is what a test of a camera found.
type TestResult struct {
	OK      bool
	Failure string // what went wrong and what to do, when not OK
	Streams []StreamSeen
	Audio   bool
	Still   bool // a picture was taken
	Notes   []string
}

// StreamSeen is one stream that works.
type StreamSeen struct {
	Large         bool
	Width, Height int
	Codec         string
	FPS           float64
}

// Overview is the Settings page.
type Overview struct {
	Cameras []CameraCard
	Mics    []MicCard
	Only    string // this copy was started to watch only this camera
	Place   PlaceView
	Naming  NamingView
	Box     BoxView
	// KeepDays is how long extra pictures are kept, 0 for ever.
	KeepDays int
	// KeepUnnamedDays is how long pictures of birds that were not named are
	// kept, 0 for the same as other pictures.
	KeepUnnamedDays int
	// The clip settings in force.
	Clips     bool
	ClipMaxGB float64
	ClipDays  int
	// ClipFolder is where new clips go, "" for the data folder. Fixed says the
	// program was started with it, so the page cannot change it.
	ClipFolder      string
	ClipFolderFixed bool
	Sound           SoundView

	HomeAssistant HomeAssistantView

	// SpeciesInfo says a text and photos about a species are fetched.
	SpeciesInfo bool

	// LogLevel is how much the program writes in its log.
	LogLevel string
}

// SoundView is how listening for birds is going.
type SoundView struct {
	On bool
	// Missing and Broken say the sound files are not there, or did not load.
	Missing, Broken bool
	// Fetch says how fetching the missing files is going, "" when it is not.
	Fetch   string
	LeftOut int64         // birds heard and left out as never recorded here
	Model   string        // the soundModel setting
	Window  time.Duration // how long its windows are
	Cameras []SoundCamera
}

// SoundCamera is how listening to one camera or microphone is going.
type SoundCamera struct {
	Name, State, Why string
	Mic              bool // a microphone of its own
	Off              bool // switched off for this one
	Windows, Dropped int64
	WindowMS         float64
}

// The states of a camera card.
const (
	CameraConnecting   = "connecting"
	CameraConnected    = "connected"
	CameraNotConnected = "not connected"
	CameraNotWatched   = "not watched"
)

// CameraCard is one camera on the Settings page.
type CameraCard struct {
	Name, State      string
	Since, LastFrame time.Time
	Failure          string
	Width, Height    int     // the stream being watched, 0 when not known
	FPS              float64 // pictures a second looked at
	// Rate is the pictures a second that have been arriving lately, and Dropped
	// and Reconnects count since the program started. /status.json gives them.
	Rate                    float64
	Dropped, Reconnects     int64
	HasLarge                bool
	LargeWidth, LargeHeight int
	Windows                 []core.Window // none for the whole picture
	WholePicture            bool          // the owner chose the whole picture
}

// PlaceChoice is one place that can be chosen: Value is "US|US-OK", "US|" for a
// whole country, or "" for somewhere else.
type PlaceChoice struct{ Value, Name string }

// PlaceGroup is one country's choices.
type PlaceGroup struct {
	Name    string
	Choices []PlaceChoice
}

// PlaceView is where the feeder is.
type PlaceView struct {
	Groups      []PlaceGroup
	Current     string // a PlaceChoice value
	Area        string // the name of the current place, "" for somewhere else
	PackMissing bool   // the file of lists is not there
	CountsFile  bool   // names come from a saved counts file
	SpeciesList bool   // a species list in the settings applies too
	Species     int    // how many species may be named, 0 when not narrowed
	Month       int    // 1 to 12, 0 when the list is not by month
	Follows     bool   // the month follows the clock
	Credit      []string
	LicenseURL  string
}

// NamingView is the naming settings in force.
type NamingView struct{ NameMin, VisitGapSeconds float64 }

// BoxView is how the box is doing.
type BoxView struct {
	Since      time.Time
	Reconnects int64
	// HasProc says the processor and memory figures could be read.
	HasProc           bool
	CoresBusy         float64
	CPUs              int
	MemoryBytes       int64
	FinderMS, NamerMS float64  // 0 when nothing has been timed yet
	Behind            []string // cameras whose pictures are being dropped
}

const tokenMax = 64

// private marks a Settings answer as one the browser must not keep, and keeps
// its address from being sent to other sites.
func private(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		h(w, r)
	}
}

func (s *Server) setupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /settings", private(s.settings))
	mux.HandleFunc("GET /settings/camera", private(s.cameraPage))
	mux.HandleFunc("GET /settings/mic", private(s.micPage))
	mux.HandleFunc("GET /settings/camera/still", private(s.cameraStill))
	for path, h := range map[string]http.HandlerFunc{
		"/settings/place":   s.setPlace,
		"/settings/naming":  s.setNaming,
		"/settings/keeping": s.setKeeping,
		"/settings/clips":   s.setClips,
		"/settings/sound":   s.setSound,
		"/settings/about":   s.setSpeciesInfo,
		"/settings/log":     s.setLogLevel,

		"/settings/homeassistant":      s.setHomeAssistant,
		"/settings/homeassistant/test": s.testHomeAssistant,
		"/settings/camera/test":        s.cameraTest,
		"/settings/camera/save":        s.cameraSave,
		"/settings/camera/remove":      s.cameraRemove,
		"/settings/camera/listen":      s.cameraListen,
		"/settings/mic/save":           s.micSave,
		"/settings/mic/remove":         s.micRemove,
	} {
		mux.HandleFunc("POST "+path, private(s.guard(s.needSetup(h))))
	}
	mux.HandleFunc("POST /settings/homeassistant/testalert", private(s.guard(s.needSetup(s.testAlert))))
	s.areaRoutes(mux)
	s.windowRoutes(mux)
}

func (s *Server) needSetup(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Setup == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}
}

func (s *Server) nameMin() float64 {
	if s.Setup != nil {
		return s.Setup.NameMin()
	}
	return s.NameMin
}

func (s *Server) noCamera() bool { return s.Setup != nil && !s.Setup.HasCamera() }

// ---- the Settings page ----

type option struct {
	Value, Text string
	On          bool
}

type cameraView struct {
	Name, Change, Badge, Class, Since, Last, Failure, Watching, Pictures string
	Connecting                                                           bool
	NoBox                                                                *noBox // suggest drawing a box
}

type settingsData struct {
	Page
	Off       bool   // there is no setup in this copy
	About     string // the version and build, for the foot of the page
	Done      string
	Cameras   []cameraView
	Mics      []MicCard
	Only      string
	Place     PlaceView
	PlaceLine string
	Sure, Gap []option
	Keep      []option
	Unnamed   []option
	Space     string
	Folder    string // where the pictures and the database are kept
	Database  string // the room the database takes
	ClipsOn   bool
	ClipRoom  []option
	ClipDays  []option
	ClipSpace string
	// The folder for clips, whether it is fixed, and whether it can be used.
	ClipFolder      string
	ClipFolderFixed bool
	ClipFolderAway  bool
	SoundOn         bool
	Tune            bool     // there is a Sound page to go to
	Sound           []string // the status lines under the switch
	Models          []option // the models sound can be named with
	Box             []row
	Behind          []string
	HA              haForm
	AboutOn         bool // text and photos about a species are fetched
	Where           whereView
	Log             []option // how much to write in the log
}

type row struct{ Name, Value string }

var doneLines = map[string]string{
	"added": "The camera is added.",
	// After step 2 of adding a camera.
	"addedbox":   "The camera is added. LiferCam looks for birds inside the box.",
	"addedboxes": "The camera is added. LiferCam looks for birds inside the boxes.",
	"addedwhole": "The camera is added. LiferCam looks for birds in the whole picture.",
	"saved":      "The camera is saved.",
	"removed":    "The camera is removed. Its visits and pictures stay.",

	"camlisten":  "Saved. LiferCam listens to that camera.",
	"camdeaf":    "Saved. LiferCam does not listen to that camera.",
	"micadded":   "The microphone is added.",
	"micsaved":   "The microphone is saved.",
	"micremoved": "The microphone is removed. What it heard stays.",
	"place":      "Saved. Names now go by the new place.",
	"naming":     "Saved. The cameras started again with the new settings.",
	"keeping":    "Saved. Older pictures are cleared within an hour.",
	"keepall":    "Saved. Every picture is kept.",
	"clips":      "Saved. New visits get a clip.",
	"noclips":    "Saved. No new clips are made.",
	"ha":         "Saved. LiferCam is connecting to the broker.",
	"haoff":      "Saved. Nothing is sent to Home Assistant.",
	"hatest":     "Sent one test event to Home Assistant: a Bird visit of type test, for a bird called Test bird. An alert that takes test events fires now.",
	"sound":      "Saved. LiferCam listens for birds.",
	"nosound":    "Saved. LiferCam does not listen.",

	"speciesinfo":   "Saved. A bird's page may ask for its text and photos.",
	"nospeciesinfo": "Saved. LiferCam asks nobody about birds.",

	"log": "Saved. The log changed at once.",
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Settings · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	d := settingsData{Page: pg, Off: s.Setup == nil, About: aboutLine(s.Version, s.Build)}
	if d.Off {
		render(w, r, settingsTmpl, d)
		return
	}
	s.fillSettings(&d, r.URL.Query().Get("done"))
	render(w, r, settingsTmpl, d)
}

// fillSettings puts the settings in force into the page.
func (s *Server) fillSettings(d *settingsData, done string) {
	o := s.Setup.Overview()
	d.HA = s.haForm(o.HomeAssistant)
	d.Done = doneLines[done]
	d.Only, d.Place, d.PlaceLine, d.Behind = o.Only, o.Place, placeLine(o.Place), o.Box.Behind
	d.Mics = o.Mics
	for _, c := range o.Cameras {
		v := s.cameraView(c)
		if len(c.Windows) == 0 && !c.WholePicture {
			n := noBoxFor(c.Name, "/settings")
			v.NoBox = &n
		}
		d.Cameras = append(d.Cameras, v)
	}
	d.Sure = choices(o.Naming.NameMin, []float64{0.5, 0.6, 0.7, 0.8, 0.9}, pct)
	d.Gap = choices(o.Naming.VisitGapSeconds, []float64{30, 60, 120}, gapText)
	d.Box = s.boxRows(o.Box)
	d.Keep = choices(float64(o.KeepDays), []float64{0, 7, 14, 30, 90, 365}, keepText)
	d.Unnamed = choices(float64(o.KeepUnnamedDays), []float64{0, 1, 3, 7, 14, 30}, unnamedText)
	d.Space = s.spaceLine()
	d.Folder, d.Database = s.Store.Folder(), "The database takes "+keep.Size(s.Store.DatabaseBytes())+"."
	d.SoundOn, d.Sound = o.Sound.On, soundLines(o.Sound)
	d.Tune = s.Sound != nil
	d.Models = soundModels(o.Sound.Model)
	d.AboutOn = o.SpeciesInfo
	d.Log = logChoices(o.LogLevel)
	d.Where = s.whereView()
	d.ClipsOn = o.Clips
	d.ClipFolder, d.ClipFolderFixed = o.ClipFolder, o.ClipFolderFixed
	if o.ClipFolder != "" {
		_, there := s.clipDisk.look(o.ClipFolder)
		d.ClipFolderAway = !there
	}
	d.ClipRoom = choices(o.ClipMaxGB, []float64{5, 10, 20, 50, 100, 200}, func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) + " GB" })
	d.ClipDays = choices(float64(o.ClipDays), []float64{0, 3, 7, 14, 30, 90}, clipDaysText)
	if used, err := s.Store.ClipBytes(); err == nil {
		d.ClipSpace = "Clips use " + keep.Size(used) + " now."
	}
}

// choices are a select's options. A value written in the settings file by hand
// is offered too, so that saving does not change it unasked.
func choices(current float64, offered []float64, text func(float64) string) []option {
	if !slices.Contains(offered, current) {
		offered = append(slices.Clone(offered), current)
		slices.Sort(offered)
	}
	var out []option
	for _, v := range offered {
		out = append(out, option{Value: strconv.FormatFloat(v, 'f', -1, 64), Text: text(v), On: v == current})
	}
	return out
}

// logChoices are the three amounts the log can be set to.
func logChoices(current string) []option {
	out := []option{
		{Value: config.LogInfo, Text: "Normal"},
		{Value: config.LogDebug, Text: "Everything (for finding a fault)"},
		{Value: config.LogWarn, Text: "Only problems"},
	}
	for i := range out {
		out[i].On = out[i].Value == current || (current == "" && out[i].Value == config.LogInfo)
	}
	return out
}

func (s *Server) setLogLevel(w http.ResponseWriter, r *http.Request) {
	level := r.PostFormValue("level")
	if !config.ValidLogLevel(level) {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetLogLevel(level); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "log")
}

func gapText(seconds float64) string {
	switch {
	case seconds == 60:
		return "1 minute"
	case seconds == 120:
		return "2 minutes"
	}
	return strconv.FormatFloat(seconds, 'f', -1, 64) + " seconds"
}

func keepText(days float64) string {
	switch days {
	case 0:
		return "Keep everything"
	case 1:
		return "1 day"
	case 365:
		return "1 year"
	}
	return strconv.FormatFloat(days, 'f', -1, 64) + " days"
}

func unnamedText(days float64) string {
	if days == 0 {
		return "Same as other pictures"
	}
	return keepText(days)
}

func clipDaysText(days float64) string {
	if days == 0 {
		return "No limit"
	}
	return keepText(days)
}

// spaceLine says how much room the pictures take and how much is left.
func (s *Server) spaceLine() string {
	if s.Pictures == nil {
		return ""
	}
	var out []string
	if used, ok := s.Pictures.Used(); ok {
		out = append(out, "Pictures use "+keep.Size(used)+" now.")
	}
	if free, ok := s.Pictures.Free(); ok {
		out = append(out, "This disk has "+keep.Size(free)+" free.")
	}
	return strings.Join(out, " ")
}

var monthNames = []string{"", "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// placeLine says in words what naming is narrowed to.
func placeLine(p PlaceView) string {
	var out string
	switch {
	case p.CountsFile:
		out = "Names come from a saved counts file. Choosing a place here replaces it."
	case p.Area == "":
		out = "Every species may be named."
	case p.Species == 0:
		out = "There is no usable list for this place, so it does not narrow the names."
	default:
		out = "Names are chosen from " + plural(p.Species, "species", "species") + ", leaning toward the birds recorded in " + p.Area
		if p.Month > 0 && p.Month < len(monthNames) {
			out += " in " + monthNames[p.Month]
		}
		out += "."
		if p.Follows {
			out += " The list follows the month."
		}
	}
	if p.SpeciesList {
		out += " A species list in the settings file also applies."
	}
	return out
}

// when is a time of day, with the day too when it is not today.
func (s *Server) when(t time.Time) string {
	t = t.In(s.loc())
	if t.Format(dayFormat) == s.now().In(s.loc()).Format(dayFormat) {
		return t.Format(clockFmt)
	}
	return t.Format("Mon 2 Jan, 3:04 pm")
}

func size(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	return strconv.Itoa(w) + " × " + strconv.Itoa(h)
}

func (s *Server) cameraView(c CameraCard) cameraView {
	v := cameraView{Name: c.Name, Change: "/settings/camera?" + url.Values{"name": {c.Name}}.Encode()}
	switch c.State {
	case CameraConnected:
		v.Badge, v.Class = "Connected", "good"
	case CameraNotConnected:
		v.Badge, v.Class, v.Failure = "Not connected", "wait", c.Failure
	case CameraConnecting:
		v.Badge, v.Connecting, v.Failure = "Connecting", true, c.Failure
	default:
		v.Badge = "Not watched by this copy"
		return v
	}
	if !c.Since.IsZero() {
		v.Since = s.when(c.Since)
	}
	if c.State != CameraConnected {
		if c.LastFrame.IsZero() {
			v.Last = "No picture yet"
		} else {
			v.Last = "Last picture " + s.when(c.LastFrame)
		}
	} else if !c.LastFrame.IsZero() {
		v.Last = "Last picture " + s.when(c.LastFrame)
	}
	what := "the stream"
	if c.HasLarge {
		what = "the small stream"
	}
	v.Watching = "Watching " + what
	if sz := size(c.Width, c.Height); sz != "" {
		v.Watching += ", " + sz
	}
	if c.FPS > 0 {
		v.Watching += ", " + strconv.FormatFloat(c.FPS, 'f', -1, 64) + " pictures a second"
	}
	if c.HasLarge {
		v.Pictures = "Keeping pictures from the large stream"
		if sz := size(c.LargeWidth, c.LargeHeight); sz != "" {
			v.Pictures += ", " + sz
		}
	}
	return v
}

func (s *Server) boxRows(b BoxView) []row {
	reconnects := "no reconnects"
	if b.Reconnects > 0 {
		reconnects = plural(int(b.Reconnects), "reconnect", "reconnects")
	}
	out := []row{{"Running since", s.when(b.Since) + ", " + reconnects}}
	if b.HasProc {
		out = append(out,
			row{"Processor, this program", strconv.FormatFloat(b.CoresBusy, 'f', 1, 64) + " of " + plural(b.CPUs, "core", "cores") + " busy"},
			row{"Memory, this program", strconv.FormatInt(b.MemoryBytes/1_000_000, 10) + " MB"})
	}
	if b.FinderMS > 0 {
		out = append(out, row{"Finding birds", strconv.FormatFloat(b.FinderMS, 'f', 0, 64) + " ms a picture"})
	}
	if b.NamerMS > 0 {
		out = append(out, row{"Naming a bird", strconv.FormatFloat(b.NamerMS/1000, 'f', 2, 64) + " s"})
	}
	return out
}

func (s *Server) done(w http.ResponseWriter, r *http.Request, what string) {
	redirect(w, r, "/settings?"+url.Values{"done": {what}}.Encode())
}

func (s *Server) setPlace(w http.ResponseWriter, r *http.Request) {
	country, state, _ := strings.Cut(r.PostFormValue("place"), "|")
	if err := s.Setup.SetPlace(country, state); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "place")
}

func (s *Server) setNaming(w http.ResponseWriter, r *http.Request) {
	sure, err1 := strconv.ParseFloat(r.PostFormValue("sure"), 64)
	gap, err2 := strconv.ParseFloat(r.PostFormValue("gap"), 64)
	if err1 != nil || err2 != nil {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetNaming(sure, gap); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "naming")
}

func (s *Server) setKeeping(w http.ResponseWriter, r *http.Request) {
	days, err := strconv.Atoi(r.PostFormValue("days"))
	unnamed, err2 := strconv.Atoi(r.PostFormValue("unnamed"))
	if err != nil || err2 != nil {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetKeeping(days, unnamed); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if days == 0 && unnamed == 0 {
		s.done(w, r, "keepall")
		return
	}
	s.done(w, r, "keeping")
}

func (s *Server) setClips(w http.ResponseWriter, r *http.Request) {
	maxGB, err1 := strconv.ParseFloat(r.PostFormValue("room"), 64)
	days, err2 := strconv.Atoi(r.PostFormValue("clipdays"))
	on := r.PostFormValue("clips")
	if err1 != nil || err2 != nil || (on != "" && on != "on") {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	// A form without the field (the folder is fixed) leaves it alone.
	var folder *string
	if v, ok := r.PostForm["folder"]; ok {
		folder = &v[0]
	}
	if err := s.Setup.SetClips(on == "on", maxGB, days, folder); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if on == "on" {
		s.done(w, r, "clips")
		return
	}
	s.done(w, r, "noclips")
}

// ---- one camera ----

func soundModels(current string) []option {
	return []option{
		{Value: config.SoundPerch, Text: "Perch 2.0 (the usual one)", On: current != config.SoundBirdnet3},
		{Value: config.SoundBirdnet3, Text: "BirdNET+ V3.0 model", On: current == config.SoundBirdnet3},
	}
}

// soundLines say in plain words how listening is going.
func soundLines(v SoundView) []string {
	seconds := "5"
	if v.Window > 0 {
		seconds = strconv.FormatFloat(v.Window.Seconds(), 'f', -1, 64)
	}
	switch {
	case v.Missing && v.Fetch != "":
		return []string{"Not listening yet: " + v.Fetch}
	case v.Missing:
		return []string{"Not listening: the sound files are not in the models folder."}
	case !v.On:
		return []string{"Not listening: switched off."}
	case v.Broken:
		return []string{"Not listening: the sound files could not be loaded. The log says why."}
	case len(v.Cameras) == 0:
		return []string{"No camera is being watched and no microphone is set up, so there is nothing to listen to."}
	}
	var out []string
	for _, c := range v.Cameras {
		line := c.Name + ": " + c.State + "."
		switch {
		case c.Off:
			line = c.Name + ": not listened to (switched off for this camera)."
			if c.Mic {
				line = c.Name + ": not listened to (switched off for this microphone)."
			}
		case c.State == "not listening" && c.Why != "":
			line = c.Name + ": not listening, " + c.Why + "."
		case c.State == "no sound":
			line = c.Name + ": this camera sends no sound."
			if c.Mic {
				line = c.Name + ": this microphone sends no sound."
			}
		}
		if c.Windows > 0 {
			line += fmt.Sprintf(" %s of %s seconds scored, %d dropped, %.0f ms each.", plural(int(c.Windows), "window", "windows"), seconds, c.Dropped, c.WindowMS)
		}
		out = append(out, line)
	}
	if v.LeftOut > 0 {
		out = append(out, "Sounds left out as birds never recorded here, or rare here this month and not clear enough: "+strconv.FormatInt(v.LeftOut, 10)+".")
	}
	return out
}

func (s *Server) setSound(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("listen")
	if on != "" && on != "on" {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	model := r.PostFormValue("model")
	if model != "" && !config.ValidSoundModel(model) {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetSound(on == "on"); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if model != "" {
		if err := s.Setup.SetSoundModel(model); err != nil {
			s.refuse(w, r, err.Error())
			return
		}
	}
	if on == "on" {
		s.done(w, r, "sound")
		return
	}
	s.done(w, r, "nosound")
}

var brands = []option{
	{Value: "reolink", Text: "Reolink"},
	{Value: "amcrest", Text: "Amcrest or Dahua"},
	{Value: "hikvision", Text: "Hikvision"},
	{Value: "tapo", Text: "Tapo"},
	{Value: "other", Text: "Other: I'll paste the addresses"},
}

type streamView struct{ Title, About string }

type cameraData struct {
	Page
	Off      bool
	F        CameraForm
	Brands   []option
	Title    string
	Button   string
	Still    string
	Streams  []streamView
	Sound    string
	Question string // asked before removing
	Areas    *areaEditor
	Window   *windowEditor
}

func (s *Server) cameraPage(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Camera · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	d := cameraData{Page: pg, Off: s.Setup == nil}
	if d.Off {
		render(w, r, cameraTmpl, d)
		return
	}
	name, token := r.URL.Query().Get("name"), r.URL.Query().Get("draft")
	if len(token) > tokenMax {
		token = ""
	}
	f, err := s.Setup.Form(name, token)
	if errors.Is(err, ErrNoCamera) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	d.F = f
	d.Title, d.Button = "Add a camera", "Add this camera"
	if f.Original != "" {
		d.Title, d.Button = "Change "+f.Original, "Save"
		d.Question = "Remove " + f.Original + "? Its visits and pictures stay."
		d.Areas = s.areaEditor(r, f.Original)
		d.Window = s.windowEditor(r, f.Original)
	}
	for _, b := range brands {
		b.On = b.Value == f.Brand
		d.Brands = append(d.Brands, b)
	}
	if res := f.Result; res != nil && res.OK {
		if res.Still {
			d.Still = "/settings/camera/still?" + url.Values{"token": {f.Token}}.Encode()
		}
		for _, st := range res.Streams {
			v := streamView{Title: "Small stream", About: "LiferCam watches this one."}
			switch {
			case st.Large:
				v = streamView{Title: "Large stream", About: "The pictures you keep come from this one."}
			case len(res.Streams) == 1:
				v = streamView{Title: "One stream", About: "LiferCam watches this one and keeps pictures from it."}
			}
			v.Title += " · " + size(st.Width, st.Height)
			if st.Codec != "" {
				v.Title += " · " + codecName(st.Codec)
			}
			if st.FPS > 0 {
				v.Title += " · " + strconv.FormatFloat(st.FPS, 'f', 0, 64) + " pictures a second"
			}
			d.Streams = append(d.Streams, v)
		}
		d.Sound = "Sound: none."
		if res.Audio {
			d.Sound = "Sound: yes, the camera has a microphone. LiferCam listens to it for birds and keeps it in video clips, when those are switched on in Settings."
		}
	}
	render(w, r, cameraTmpl, d)
}

// codecName is a video format as people know it: ffmpeg says "hevc" for H.265.
func codecName(codec string) string {
	switch strings.ToLower(codec) {
	case "hevc", "h265":
		return "H.265"
	case "h264", "avc":
		return "H.264"
	case "mjpeg":
		return "MJPEG"
	}
	return codec
}

func (s *Server) cameraStill(w http.ResponseWriter, r *http.Request) {
	if s.Setup == nil {
		http.NotFound(w, r)
		return
	}
	jpeg, ok := s.Setup.Still(r.URL.Query().Get("token"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(jpeg) //nolint:errcheck // the reader went away
}

func cameraInput(r *http.Request) CameraInput {
	f := r.PostFormValue
	token := f("token")
	if len(token) > tokenMax {
		token = ""
	}
	return CameraInput{
		Original: f("original"), Token: token, Name: f("name"), Brand: f("brand"), Address: f("address"),
		User: f("user"), Password: f("password"), SmallURL: f("smallurl"), LargeURL: f("largeurl"),
	}
}

func (s *Server) toDraft(w http.ResponseWriter, r *http.Request, token string) {
	redirect(w, r, "/settings/camera?"+url.Values{"draft": {token}}.Encode())
}

func (s *Server) cameraTest(w http.ResponseWriter, r *http.Request) {
	s.toDraft(w, r, s.Setup.Test(r.Context(), cameraInput(r)))
}

func (s *Server) cameraSave(w http.ResponseWriter, r *http.Request) {
	in := cameraInput(r)
	token, ok := s.Setup.Save(in)
	switch {
	case !ok:
		s.toDraft(w, r, token)
	case in.Original == "":
		// Step 2: where to look. The name is saved without outer spaces.
		redirect(w, r, "/settings/camera/where?"+url.Values{"name": {strings.TrimSpace(in.Name)}}.Encode())
	default:
		s.done(w, r, "saved")
	}
}

func (s *Server) cameraRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.Setup.Remove(r.PostFormValue("name")); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "removed")
}
