package web

// The Home Assistant section of the Settings page. The broker's password goes
// one way only: nothing here has a field to carry it back.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HomeAssistantInput is what the form sends.
type HomeAssistantInput struct {
	On, TLS, RemovePassword bool
	Host                    string
	Port                    int
	User, Password          string // Password "" keeps the one held
	Prefix, PageURL         string
	// ProxyFrom is the Home Assistant machine's address; nil leaves it alone (the
	// form had no such field: -proxy-from holds it).
	ProxyFrom *string
	Token     string // the test this form came from, "" for none
}

// HomeAssistantView is the settings in force and how the link is doing.
type HomeAssistantView struct {
	On, TLS         bool
	Host            string
	Port            int
	User            string
	HasPassword     bool
	Prefix, PageURL string
	// ProxyFrom is the trusted proxy's address; Fixed says the program was
	// started with it, so the page cannot change it.
	ProxyFrom      string
	ProxyFromFixed bool
	Connected      bool
	Since          time.Time
	Problem        string
}

// haForm is the section as the page fills it.
type haForm struct {
	On, TLS, HasPassword bool
	Host, Port, User     string
	Prefix, PageURL      string
	ProxyFrom            string
	ProxyFromFixed       bool
	Line, Result, Token  string
}

func (s *Server) haForm(v HomeAssistantView) haForm {
	f := haForm{On: v.On, TLS: v.TLS, HasPassword: v.HasPassword, Host: v.Host, Port: "1883",
		User: v.User, Prefix: v.Prefix, PageURL: v.PageURL,
		ProxyFrom: v.ProxyFrom, ProxyFromFixed: v.ProxyFromFixed}
	if v.Port > 0 {
		f.Port = strconv.Itoa(v.Port)
	}
	if f.Prefix == "" {
		f.Prefix = "homeassistant"
	}
	switch {
	case !v.On:
		f.Line = "Off. Nothing is sent anywhere."
	case v.Connected:
		f.Line = "Connected since " + s.when(v.Since) + "."
	case v.Problem != "":
		f.Line = "Not connected: " + v.Problem + ". LiferCam keeps trying."
	default:
		f.Line = "Connecting. Reload this page in a moment to see how it went."
	}
	return f
}

// haInput reads the form; ok is false after the refusal was sent.
func (s *Server) haInput(w http.ResponseWriter, r *http.Request) (in HomeAssistantInput, ok bool) {
	in = HomeAssistantInput{
		On: r.PostFormValue("on") == "on", TLS: r.PostFormValue("tls") == "on",
		RemovePassword: r.PostFormValue("removepassword") == "on",
		Host:           strings.TrimSpace(r.PostFormValue("host")),
		User:           r.PostFormValue("user"), Password: r.PostFormValue("password"),
		Prefix: strings.TrimSpace(r.PostFormValue("prefix")), PageURL: strings.TrimSpace(r.PostFormValue("pageurl")),
		Token: r.PostFormValue("token"),
	}
	// PostFormValue above has read the form.
	if v, there := r.PostForm["proxyfrom"]; there {
		typed := strings.TrimSpace(v[0])
		in.ProxyFrom = &typed
	}
	if len(in.Token) > tokenMax {
		in.Token = ""
	}
	if port := strings.TrimSpace(r.PostFormValue("port")); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			s.refuse(w, r, "The port must be a number from 1 to 65535.")
			return in, false
		}
		in.Port = n
	}
	return in, true
}

func (s *Server) setHomeAssistant(w http.ResponseWriter, r *http.Request) {
	in, ok := s.haInput(w, r)
	if !ok {
		return
	}
	if err := s.Setup.SetHomeAssistant(in); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if in.On {
		s.done(w, r, "ha")
		return
	}
	s.done(w, r, "haoff")
}

// testHomeAssistant answers with the Settings page itself: what was typed
// stays in the form, with what happened under the button.
func (s *Server) testHomeAssistant(w http.ResponseWriter, r *http.Request) {
	in, ok := s.haInput(w, r)
	if !ok {
		return
	}
	line, token, err := s.Setup.TestHomeAssistant(r.Context(), in)
	if err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	pg, err := s.page(r, "Settings · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	pg.Next = "/settings"
	d := settingsData{Page: pg}
	s.fillSettings(&d, "")
	d.HA.On, d.HA.TLS, d.HA.Host, d.HA.User = in.On, in.TLS, in.Host, in.User
	d.HA.Prefix, d.HA.PageURL, d.HA.Result, d.HA.Token = in.Prefix, in.PageURL, line, token
	if in.ProxyFrom != nil {
		d.HA.ProxyFrom = *in.ProxyFrom
	}
	if in.Port > 0 {
		d.HA.Port = strconv.Itoa(in.Port)
	}
	render(w, r, settingsTmpl, d)
}

// testAlert sends one test event and says on the page what was done.
func (s *Server) testAlert(w http.ResponseWriter, r *http.Request) {
	if err := s.Setup.TestAlert(r.Context()); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	s.done(w, r, "hatest")
}
