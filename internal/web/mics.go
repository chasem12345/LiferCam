package web

// The page of one microphone, and the switch that says whether a camera is
// listened to.

import (
	"errors"
	"net/http"
)

// The kinds of microphone.
const (
	MicNetwork = "network"
	MicUSB     = "usb"
)

// ErrNoMic is returned by MicForm for a microphone that is not in the
// settings.
var ErrNoMic = errors.New("there is no microphone of that name")

// MicCard is one microphone on the Settings page. It has no network address on
// purpose.
type MicCard struct {
	Name   string
	USB    bool
	Device string // of a USB microphone
	Listen bool
}

// SoundDevice is a capture device of this computer.
type SoundDevice struct{ Device, Name string }

// MicForm is the microphone page. It has no password field on purpose.
type MicForm struct {
	Original, Name, Kind string
	Address, User        string // of a network one; Address holds no password
	HasPassword          bool   // a password is held; an empty box keeps it
	KeepAddress          bool   // the saved address is not shown; an empty box keeps it
	Device               string
	Devices              []SoundDevice
	Listen               bool
}

// MicInput is what the microphone form sends.
type MicInput struct {
	Original                string // "" when adding
	Name, Kind              string
	Address, User, Password string
	Device                  string
	Listen                  bool
}

type micData struct {
	Page
	Off      bool
	F        MicForm
	Title    string
	Button   string
	Question string // asked before removing
}

func (s *Server) micPage(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Microphone · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	d := micData{Page: pg, Off: s.Setup == nil}
	if d.Off {
		render(w, r, micTmpl, d)
		return
	}
	f, err := s.Setup.MicForm(r.URL.Query().Get("name"))
	if errors.Is(err, ErrNoMic) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	d.F, d.Title, d.Button = f, "Add a microphone", "Add this microphone"
	if f.Original != "" {
		d.Title, d.Button = "Change "+f.Original, "Save"
		d.Question = "Remove " + f.Original + "? What it heard stays."
	}
	render(w, r, micTmpl, d)
}

func (s *Server) micSave(w http.ResponseWriter, r *http.Request) {
	f := r.PostFormValue
	in := MicInput{Original: f("original"), Name: f("name"), Kind: f("kind"), Address: f("address"),
		User: f("user"), Password: f("password"), Device: f("device"), Listen: f("listen") == "on"}
	if err := s.Setup.SaveMic(in); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if in.Original == "" {
		s.done(w, r, "micadded")
		return
	}
	s.done(w, r, "micsaved")
}

func (s *Server) micRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.Setup.RemoveMic(r.PostFormValue("name")); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "micremoved")
}

func (s *Server) cameraListen(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("listen")
	if on != "" && on != "on" {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetCameraListen(r.PostFormValue("name"), on == "on"); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if on == "on" {
		s.done(w, r, "camlisten")
		return
	}
	s.done(w, r, "camdeaf")
}
