package web

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTheAboutLineTellsTwoBuildsOfOneVersionApart(t *testing.T) {
	when := time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)
	for _, c := range []struct {
		version string
		b       Build
		want    string
	}{
		{"0.1", Build{}, "LiferCam 0.1"},
		{"0.1", Build{Commit: "5657f8c7a1b2"}, "LiferCam 0.1, build 5657f8c7a1b2"},
		{"0.1", Build{Commit: "5657f8c7a1b2", Committed: when}, "LiferCam 0.1, build 5657f8c7a1b2 of 26 Dec 2026"},
		{"0.1", Build{Commit: "5657f8c7a1b2", Committed: when, Changed: true}, "LiferCam 0.1, build 5657f8c7a1b2 of 26 Dec 2026, with changes made after it"},
		{"", Build{Commit: "5657f8c7a1b2"}, ""},
	} {
		if got := aboutLine(c.version, c.b); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestStatusAndSettingsSayTheBuild(t *testing.T) {
	f := newFixture(t)
	on := false
	s := &Server{Store: f.st, Setup: soundSetup{view: SoundView{On: true}, on: &on}, Version: "0.1"}
	srv := newServer(t, s)
	// A build that does not know its commit says the version alone.
	var report struct {
		Version string
		Build   *Build
	}
	_, body := get(t, srv, "/status.json")
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatal(err)
	}
	if report.Version != "0.1" || report.Build != nil {
		t.Errorf("without a commit: %+v", report)
	}
	_, body = get(t, srv, "/settings")
	want(t, "settings", body, "LiferCam 0.1</p>")

	s.Build = Build{Commit: "5657f8c7a1b2", Committed: time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)}
	_, body = get(t, srv, "/status.json")
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatal(err)
	}
	if report.Build == nil || report.Build.Commit != "5657f8c7a1b2" || !report.Build.Committed.Equal(s.Build.Committed) || report.Build.Changed {
		t.Errorf("with a commit: %+v", report.Build)
	}
	_, body = get(t, srv, "/settings")
	want(t, "settings", body, "LiferCam 0.1, build 5657f8c7a1b2 of 26 Dec 2026</p>")
}
