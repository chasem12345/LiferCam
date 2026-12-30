package setup

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

func TestTheExactLocationIsKeptInTheSettingsAndNeverLogged(t *testing.T) {
	var logged bytes.Buffer
	path := t.TempDir() + "/lifercam.json"
	c := &config.Config{Country: "US", State: "US-OK"}
	c.Defaults()
	s := New(Options{Path: path, Config: c, Log: slog.New(slog.NewTextHandler(&logged, nil))})
	if w := s.Whereabouts(); w.Latitude != nil || w.State != "US-OK" {
		t.Fatal(w)
	}
	if err := s.SetLocation("36.15398", "-95.99277"); err != nil {
		t.Fatal(err)
	}
	if w := s.Whereabouts(); w.Latitude == nil || *w.Latitude != 36.15398 || *w.Longitude != -95.99277 {
		t.Fatal(w)
	}
	if got, err := config.Load(path, false); err != nil || got.Latitude == nil || *got.Longitude != -95.99277 {
		t.Fatal(got, err)
	}
	if err := s.SetLocation("north", "-95.99277"); err == nil {
		t.Fatal("a bad value was saved")
	}
	if s.Whereabouts().Latitude == nil {
		t.Error("a bad value changed what was saved")
	}
	if err := s.SetLocation("", ""); err != nil || s.Whereabouts().Latitude != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), "36.15") || strings.Contains(logged.String(), "95.99") {
		t.Errorf("the location is in the log: %s", logged.String())
	}
}

// The page and the real setup together: what is typed on Settings changes the
// summary's sunrise at once.
func TestTypingTheLocationOnSettingsChangesTheSummary(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := &config.Config{Country: "US", State: "US-OK"}
	c.Defaults()
	s := New(Options{Path: t.TempDir() + "/lifercam.json", Config: c, Box: &fakeBox{}, Place: &fakePlace{}})
	srv := httptest.NewServer((&web.Server{Store: st, Setup: s, Loc: time.UTC}).Handler())
	defer srv.Close()
	page := func(path string) string {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	if body := page("/summary"); !strings.Contains(body, "for the middle of your state") {
		t.Error("before: not the middle of the state")
	}
	req, _ := http.NewRequest("POST", srv.URL+"/settings/where", strings.NewReader("latitude=36.154&longitude=-95.992"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", srv.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if body := page("/summary"); !strings.Contains(body, "for your exact location") {
		t.Error("after: not the exact location")
	}
	settings := page("/settings")
	if !strings.Contains(settings, `value="36.154"`) || !strings.Contains(settings, "Where exactly") {
		t.Error("the card does not show what was saved")
	}
}
