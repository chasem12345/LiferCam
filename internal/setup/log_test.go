package setup

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

func TestTheLogSettingChangesTheLogAtOnceAndIsKept(t *testing.T) {
	r := newRig(t)
	var level slog.LevelVar
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: &level}))
	r.s.o.LogLevel, r.s.o.Log = &level, log
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	defer srv.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	choose := func(value string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/settings/log", strings.NewReader(url.Values{"level": {value}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", srv.URL)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Location")
	}

	for value, want := range map[string]slog.Level{"debug": slog.LevelDebug, "warn": slog.LevelWarn, "info": slog.LevelInfo} {
		if code, to := choose(value); code != 303 || to != "/settings?done=log" {
			t.Fatalf("%s: %d %q", value, code, to)
		}
		if level.Level() != want {
			t.Errorf("%s: the log goes by %v", value, level.Level())
		}
		c, err := config.Load(r.path, false)
		if err != nil || c.LogLevel != value {
			t.Errorf("%s was not kept: %v %v", value, c, err)
		}
	}
	was := level.Level()
	for _, bad := range []string{"", "loud", "DEBUG "} {
		if code, _ := choose(bad); code != 400 {
			t.Errorf("%q: %d", bad, code)
		}
	}
	if level.Level() != was {
		t.Errorf("a strange value changed the log to %v", level.Level())
	}
}

func TestTheSettingsPageShowsHowMuchTheLogHolds(t *testing.T) {
	r := newRig(t)
	if err := r.s.SetLogLevel("warn"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body bytes.Buffer
	body.ReadFrom(resp.Body)
	for _, want := range []string{"How much the program writes in its log", "Everything (for finding a fault)", `<option value="warn" selected>Only problems</option>`} {
		if !strings.Contains(body.String(), want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestAStrangeLogWordInTheFileIsRefused(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(r.path, []byte(`{"logLevel": "loud"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(r.path, false); err == nil {
		t.Error("loud was accepted")
	}
	if err := os.WriteFile(r.path, []byte(`{"logLevel": " Debug "}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(r.path, false); err != nil || c.LogLevel != "debug" {
		t.Errorf("Debug written by hand: %v %v", c, err)
	}
}
