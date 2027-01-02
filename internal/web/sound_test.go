package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

// record gives the run of sound heard `after` the fixture's start a recording,
// and returns it.
func (f *fixture) record(t *testing.T, run, species string, after time.Duration) store.HeardRun {
	t.Helper()
	f.hear(t, run, species, after)
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC).Add(after)
	dir := t.TempDir()
	sound, picture := filepath.Join(dir, "s.m4a"), filepath.Join(dir, "s.png")
	os.WriteFile(sound, []byte("the recording"), 0o644) //nolint:errcheck
	os.WriteFile(picture, []byte("the picture"), 0o644) //nolint:errcheck
	if err := f.st.SaveSound(run, "feeder", species, at, sound, picture); err != nil {
		t.Fatal(err)
	}
	runs, err := f.st.HeardRuns(run, at, at.Add(time.Millisecond))
	if err != nil || len(runs) == 0 {
		t.Fatal(runs, err)
	}
	return runs[0]
}

const dayOfSounds = "/heard?day=2026-12-23"

func TestTheDaysSoundsOpenToEachRun(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("jay", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	a := f.record(t, f.r1, "jay", time.Minute)
	f.hear(t, f.r1, "jay", 2*time.Minute) // no recording
	f.record(t, f.r2, "card", 4*time.Hour)
	n := strconv.FormatInt(a.ID, 10)

	_, body := get(t, f.srv, "/")
	want(t, "day page", body, `&times; 2</span><span class="dim">last at 10:02 am`, `href="/heard?day=2026-12-23&amp;id=jay#s-jay">Listen</a>`, "The sounds of this day")
	// The feed plays the sounds too, so the page never reloads in the middle of one.
	if !strings.Contains(body, "<audio") || strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("the day page has no players, or reloads itself in the middle of a sound")
	}
	_, body = get(t, f.srv, dayOfSounds+"&id=jay")
	want(t, "sounds page", body, `id="s-jay" style="margin-top:12px" open>`, `id="s-card" style="margin-top:12px">`,
		"10:01 am", "80% sure", `src="/media/`, ".png", `<audio controls preload="none" src="/heard/sound?n=`+n+`">`,
		`data-raw="/heard/sound?n=`+n+`&amp;raw=1"`, "Raw sound", `href="/heard/sound?n=`+n+`&amp;raw=1&amp;save=1">Save</a>`,
		"No recording is kept for this one.", "Not this bird", "Never name this here")
	if strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("the sounds page reloads itself")
	}
	if _, body = get(t, f.srv, "/heard?day=2026-12-20"); !strings.Contains(body, "Nothing was heard on this day.") {
		t.Error("an empty day")
	}
	f.hear(t, f.r1, "wren", 2*time.Second)
	_, body = get(t, f.srv, f.visitPage1)
	want(t, "visit page", body, `href="/heard?day=2026-12-23">Listen to the day's sounds</a>`)
}

func TestASpeciesPagePlaysItsNewestSounds(t *testing.T) {
	f := newFixture(t)
	if _, body := get(t, f.srv, "/species?id=jay"); strings.Contains(body, "<h2>Sounds</h2>") {
		t.Error("sounds of a bird never heard")
	}
	for i := range 7 {
		f.record(t, f.r1, "jay", time.Duration(i)*time.Minute)
	}
	_, body := get(t, f.srv, "/species?id=jay")
	want(t, "species page", body, "<h2>Sounds</h2>", "Wed 23 Dec 2026, 10:06 am", "Never name this here", "Raw sound")
	if n := strings.Count(body, "<audio"); n != speciesSounds {
		t.Errorf("%d players", n)
	}
}

func TestNotThisBirdTakesARunOutAndUndoPutsItBack(t *testing.T) {
	f := newFixture(t)
	a := f.record(t, f.r1, "jay", time.Minute)
	form := url.Values{"id": {strconv.FormatInt(a.ID, 10)}, "next": {dayOfSounds}}
	code, to, _ := post(t, f.srv, "/heard/notbird", form, nil)
	if code != 303 || to != dayOfSounds+"&notheard="+form.Get("id") {
		t.Fatalf("%d %q", code, to)
	}
	_, body := get(t, f.srv, to)
	want(t, "after", body, "Taken out: Blue Jay heard at 10:01 am no longer counts.", `action="/heard/putback"`, ">Undo</button>",
		"Taken out by you", "Put back", "Nothing was heard on this day.")
	// The day page still leads there, with no Listen line left.
	_, body = get(t, f.srv, "/?day=2026-12-23")
	want(t, "day page", body, "The sounds of this day")
	if strings.Contains(body, `id=jay`) {
		t.Error("it is still listed as heard")
	}
	code, to, _ = post(t, f.srv, "/heard/putback", url.Values{"id": form["id"], "next": {to}}, nil)
	if code != 303 || to != dayOfSounds+"&putback=1" {
		t.Fatalf("%d %q", code, to)
	}
	_, body = get(t, f.srv, to)
	want(t, "put back", body, "Put back. It counts again.", "Blue Jay", "<audio")
	for _, bad := range []url.Values{{}, {"id": {"x"}}} {
		if code, _, _ = post(t, f.srv, "/heard/notbird", bad, nil); code != 400 {
			t.Errorf("%v gave %d", bad, code)
		}
	}
	if code, _, _ = post(t, f.srv, "/heard/notbird", url.Values{"id": {"999"}}, nil); code != 404 {
		t.Errorf("no such run gave %d", code)
	}
}

func TestNeverNameThisHereHidesItFromHeardAndSeen(t *testing.T) {
	f := newFixture(t)
	f.record(t, f.r1, "wren", time.Minute)
	code, to, _ := post(t, f.srv, "/heard/never", url.Values{"species": {"wren"}, "next": {dayOfSounds}}, nil)
	if code != 303 || !strings.HasPrefix(to, dayOfSounds+"&undo=") {
		t.Fatalf("%d %q", code, to)
	}
	_, body := get(t, f.srv, to)
	want(t, "after", body, "Carolina Wren will never be named here.", `action="/check/undo"`, "Nothing was heard on this day.")
	if _, body = get(t, f.srv, "/species?id=wren"); strings.Contains(body, "<audio") || strings.Contains(body, "Never name this here") {
		t.Error("a ruled out species still has its sounds")
	}
	// The picture side knows it too: the wren's visit is an unknown bird.
	if e := f.eff(t, f.r2, "v1"); e.Species != "" || e.RuledOut != "wren" {
		t.Errorf("the visit: %+v", e)
	}
	id := strings.TrimPrefix(to, dayOfSounds+"&undo=")
	post(t, f.srv, "/check/undo", url.Values{"id": {id}, "next": {to}}, nil)
	if _, body = get(t, f.srv, dayOfSounds); !strings.Contains(body, "Carolina Wren") {
		t.Error("undo did not bring it back")
	}
	if code, _, _ = post(t, f.srv, "/heard/never", url.Values{"species": {"nobody"}}, nil); code != 400 {
		t.Errorf("an unknown species gave %d", code)
	}
}

func TestTheHeardAnswersRefuseAnotherSite(t *testing.T) {
	f := newFixture(t)
	a := f.record(t, f.r1, "jay", time.Minute)
	id := url.Values{"id": {strconv.FormatInt(a.ID, 10)}, "species": {"jay"}}
	for _, path := range []string{"/heard/notbird", "/heard/putback", "/heard/never"} {
		if code, _, _ := post(t, f.srv, path, id, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 {
			t.Errorf("%s from another site gave %d", path, code)
		}
		if code, _ := get(t, f.srv, path+"?"+id.Encode()); code == 200 {
			t.Errorf("%s answers a GET", path)
		}
	}
	fe, _ := f.st.Feeder()
	got, _, _ := f.st.HeardByID(a.ID)
	if got.NotBird || fe["jay"].Answer != "" {
		t.Error("something changed")
	}
}

func TestASoundIsPlayedCleanedUpOrRawAndCanBeSaved(t *testing.T) {
	f := newFixture(t)
	a := f.record(t, f.r1, "jay", time.Minute)
	made := 0
	fail := false
	s := &Server{Store: f.st, Names: names, Loc: time.UTC, Clean: func(_ context.Context, path string) ([]byte, error) {
		made++
		if fail || !strings.HasSuffix(path, ".m4a") {
			return nil, errors.New("no")
		}
		return []byte("RIFF cleaned"), nil
	}}
	srv := newServer(t, s)
	at := "/heard/sound?n=" + strconv.FormatInt(a.ID, 10)
	fetch := func(path, rng string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b strings.Builder
		buf := make([]byte, 100)
		for {
			n, err := resp.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				return resp, b.String()
			}
		}
	}
	resp, body := fetch(at, "")
	if resp.Header.Get("Content-Type") != "audio/wav" || body != "RIFF cleaned" {
		t.Errorf("cleaned: %v %q", resp.Header, body)
	}
	// A player asks in pieces; the clip is made once.
	resp, body = fetch(at, "bytes=5-")
	if resp.StatusCode != 206 || body != "cleaned" || made != 1 {
		t.Errorf("a piece: %d %q, made %d times", resp.StatusCode, body, made)
	}
	resp, body = fetch(at+"&raw=1", "")
	if resp.Header.Get("Content-Type") != "audio/mp4" || body != "the recording" || resp.Header.Get("Content-Disposition") != "" {
		t.Errorf("raw: %v %q", resp.Header, body)
	}
	resp, _ = fetch(at+"&raw=1&save=1", "")
	if got := resp.Header.Get("Content-Disposition"); got != `attachment; filename="Blue-Jay-2026-12-23-10.01.00.m4a"` {
		t.Errorf("saved as %q", got)
	}
	b := f.record(t, f.r1, "card", 2*time.Minute)
	fail = true
	if resp, body = fetch("/heard/sound?n="+strconv.FormatInt(b.ID, 10), ""); resp.StatusCode != 500 || !strings.Contains(body, "Raw sound") {
		t.Errorf("when it cannot be cleaned: %d %q", resp.StatusCode, body)
	}
	os.Remove(filepath.Join(f.st.MediaDir(), filepath.FromSlash(a.SoundFile))) //nolint:errcheck
	for _, path := range []string{at + "&raw=1", "/heard/sound?n=999", "/heard/sound?n=x"} {
		if resp, _ = fetch(path, ""); resp.StatusCode != 404 {
			t.Errorf("%s gave %d", path, resp.StatusCode)
		}
	}
}

func TestSettingsSayThatSoundClipsAreKept(t *testing.T) {
	f := newFixture(t)
	on := false
	srv := newServer(t, &Server{Store: f.st, Setup: soundSetup{view: SoundView{On: true}, on: &on}})
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, "A short sound clip is kept for each bird heard, even when video clips are off")
}

func newServer(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv
}
