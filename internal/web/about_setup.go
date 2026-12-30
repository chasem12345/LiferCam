package web

// The "About the birds" switch of the Settings page.

import "net/http"

func (s *Server) setSpeciesInfo(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("speciesinfo")
	if on != "" && on != "on" {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Setup.SetSpeciesInfo(on == "on"); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	if on == "on" {
		s.done(w, r, "speciesinfo")
		return
	}
	s.done(w, r, "nospeciesinfo")
}
