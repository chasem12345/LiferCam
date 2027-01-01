package web

// /status.json: how the box is doing, for tools that watch it. It only reads.
//
// It never holds a camera's address, a user name, a password or where exactly
// the feeder is: nothing here is given any of them, and the free-text problem of
// the Home Assistant link, which could quote one, is left out.

import (
	"encoding/json"
	"math"
	"net/http"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/store"
)

type statusReport struct {
	// Run, Status and Health are the live run's id and each camera's own
	// figures.
	Run    string `json:"run"`
	Status any    `json:"status"`
	Health any    `json:"health,omitempty"`

	Version string     `json:"version,omitempty"`
	Build   *Build     `json:"build,omitempty"`
	Started *time.Time `json:"started,omitempty"`
	// Cameras, Listening and HomeAssistant are there when this copy watches
	// cameras.
	Cameras       []statusCamera       `json:"cameras,omitempty"`
	Listening     *statusListening     `json:"listening,omitempty"`
	Today         *statusToday         `json:"today,omitempty"`
	Room          statusRoom           `json:"room"`
	HomeAssistant *statusHomeAssistant `json:"homeAssistant,omitempty"`
}

type statusCamera struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// State is "connected", "connecting", "not connected" or "not watched".
	State             string     `json:"state"`
	PicturesPerSecond float64    `json:"picturesPerSecond"`
	LastPicture       *time.Time `json:"lastPicture,omitempty"`
	FramesDropped     int64      `json:"framesDropped"`
	Reconnects        int64      `json:"reconnects"`
	// Windows is the boxes birds are looked for in, left out for the whole
	// picture.
	Windows []core.Window `json:"windows,omitempty"`
}

type statusListening struct {
	On      bool   `json:"on"`
	Working bool   `json:"working"` // at least one camera is being listened to
	Problem string `json:"problem,omitempty"`
}

type statusToday struct {
	Date string `json:"date"`
	// Visits and Species count what counts for a species, as Home Assistant's
	// "today" sensors do; SpeciesHeard the species heard.
	Visits       int `json:"visits"`
	Species      int `json:"species"`
	SpeciesHeard int `json:"speciesHeard"`
}

type statusRoom struct {
	// PictureBytes is left out until the pictures have been measured.
	PictureBytes  *int64 `json:"pictureBytes,omitempty"`
	ClipBytes     *int64 `json:"clipBytes,omitempty"`
	SoundBytes    *int64 `json:"soundBytes,omitempty"`
	DatabaseBytes int64  `json:"databaseBytes"`
	FreeBytes     *int64 `json:"freeBytes,omitempty"`
	// ClipFreeBytes is the room left in the clip folder, when one is set and
	// can be reached.
	ClipFreeBytes *int64 `json:"clipFreeBytes,omitempty"`
	// Limits are the owner's; nil in a copy with no Settings page.
	Limits *statusLimits `json:"limits,omitempty"`
}

// statusLimits are the settings that keep the folder small; 0 days is no limit.
type statusLimits struct {
	ClipAndSoundBytes  int64 `json:"clipAndSoundBytes"`
	ClipDays           int   `json:"clipDays"`
	PictureDays        int   `json:"pictureDays"`
	UnnamedPictureDays int   `json:"unnamedPictureDays"`
}

type statusHomeAssistant struct {
	Connected bool       `json:"connected"`
	Since     *time.Time `json:"since,omitempty"`
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	out := statusReport{Run: s.ActiveRun, Version: s.Version, Started: timeOrNil(s.Started)}
	if s.Build.Commit != "" {
		out.Build = &s.Build
	}
	if s.Status != nil {
		out.Status = s.Status()
	}
	if s.Health != nil {
		out.Health = s.Health()
	}
	// The cameras, listening and Home Assistant are what the Settings page
	// reads, so the two never differ.
	if s.Setup != nil {
		o := s.Setup.Overview()
		out.Cameras = statusCameras(o.Cameras)
		out.Listening = listening(o.Sound)
		out.Room.Limits = &statusLimits{ClipAndSoundBytes: int64(o.ClipMaxGB * 1e9), ClipDays: o.ClipDays,
			PictureDays: o.KeepDays, UnnamedPictureDays: o.KeepUnnamedDays}
		if ha := o.HomeAssistant; ha.On {
			out.HomeAssistant = &statusHomeAssistant{Connected: ha.Connected}
			if ha.Connected {
				out.HomeAssistant.Since = timeOrNil(ha.Since)
			}
		}
	}
	// A part that cannot be read is left out: the answer itself is what the
	// health check waits for.
	out.Today = s.today()
	out.Room.DatabaseBytes = s.Store.DatabaseBytes()
	if clips, sounds, err := s.Store.ClipAndSoundBytes(); err == nil {
		out.Room.ClipBytes, out.Room.SoundBytes = &clips, &sounds
	}
	if s.Pictures != nil {
		if used, ok := s.Pictures.Cached(); ok {
			out.Room.PictureBytes = &used
		}
		if free, ok := s.Pictures.Free(); ok {
			out.Room.FreeBytes = &free
		}
	}
	if dir := s.Store.ClipFolder(); dir != "" {
		if free, there := s.clipDisk.look(dir); there && free != nil {
			out.Room.ClipFreeBytes = free
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out) //nolint:errcheck // the reader went away
}

func statusCameras(cards []CameraCard) []statusCamera {
	var out []statusCamera
	for _, c := range cards {
		out = append(out, statusCamera{Name: c.Name, Connected: c.State == CameraConnected, State: c.State,
			PicturesPerSecond: math.Round(c.Rate*10) / 10, LastPicture: timeOrNil(c.LastFrame),
			FramesDropped: c.Dropped, Reconnects: c.Reconnects, Windows: c.Windows})
	}
	return out
}

func listening(v SoundView) *statusListening {
	out := &statusListening{On: v.On}
	for _, c := range v.Cameras {
		if v.On && c.State == "listening" {
			out.Working = true
		}
	}
	switch {
	case !v.On:
	case v.Missing && v.Fetch != "":
		out.Problem = v.Fetch
	case v.Missing:
		out.Problem = "the sound files are not in the models folder"
	case v.Broken:
		out.Problem = "the sound files could not be loaded"
	case !out.Working:
		out.Problem = "no camera is being listened to"
	}
	return out
}

// today is today's counts in the page's own time zone, nil when they cannot be
// read.
func (s *Server) today() *statusToday {
	day := s.startOfDay(s.now())
	next := day.AddDate(0, 0, 1)
	out := &statusToday{Date: day.Format(dayFormat)}
	species := map[string]bool{}
	err := s.Store.EachVisitIn(day, next, func(v store.Counted, counted bool) {
		if counted {
			out.Visits++
			species[v.Species] = true
		}
	})
	if err != nil {
		return nil
	}
	out.Species = len(species)
	feeder, err := s.Store.Feeder()
	if err != nil {
		return nil
	}
	heard, err := s.Store.HeardIn("", day, next)
	if err != nil {
		return nil
	}
	for _, h := range heard {
		if feeder[h.Species].Answer != store.AnswerNever {
			out.SpeciesHeard++
		}
	}
	return out
}
