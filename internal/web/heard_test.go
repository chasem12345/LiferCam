package web

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

// hear records runs of sound in a run, at a time after the fixture's start.
func (f *fixture) hear(t *testing.T, run, species string, after time.Duration) {
	t.Helper()
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC).Add(after)
	if err := f.st.SaveHeard(run, []store.Heard{{Camera: "feeder", Species: species, Start: at, End: at.Add(5 * time.Second), P: 0.8, Windows: 1}}); err != nil {
		t.Fatal(err)
	}
}

func TestTheDayPageListsWhatWasHeardOneLineASpecies(t *testing.T) {
	f := newFixture(t)
	if _, body := get(t, f.srv, "/"); strings.Contains(body, "<h2>Heard</h2>") {
		t.Error("a heard section with nothing heard")
	}
	for i := 0; i < 40; i++ {
		f.hear(t, f.r1, "jay", time.Duration(i)*time.Minute)
	}
	f.hear(t, f.r2, "card", 4*time.Hour)
	f.hear(t, f.replay, "rare", 5*time.Hour)
	_, body := get(t, f.srv, "/")
	want(t, "day page", body, "<h2>Heard</h2>", `&times; 40</span><span class="dim">last at 10:39 am`, `&times; 1</span><span class="dim">last at 2:00 pm`, `href="/species?id=jay"`)
	heard := card(t, body, "Heard")
	if n := strings.Count(heard, `href="/species?id=jay"`); n != 1 {
		t.Errorf("the jay has %d lines", n)
	}
	if strings.Contains(body, `href="/species?id=rare"`) {
		t.Error("a replay's sound is on the day")
	}
}

func TestADayWithOnlySoundsIsTheDayShown(t *testing.T) {
	f := newFixture(t)
	f.hear(t, f.r2, "jay", 48*time.Hour)
	_, body := get(t, f.srv, "/")
	want(t, "day page", body, "Fri 25 Dec 2026", "<h2>Heard</h2>")
}

func TestAVisitPageSaysWhatWasHeardDuringIt(t *testing.T) {
	f := newFixture(t)
	// The first visit is 10:00:00 to 10:00:09.
	f.hear(t, f.r1, "wren", -25*time.Second) // ends 20 s before
	f.hear(t, f.r1, "card", 2*time.Second)   // the visit's own bird
	f.hear(t, f.r1, "jay", 38*time.Second)   // starts 29 s after
	f.hear(t, f.r1, "rare", 50*time.Second)  // too late
	_, body := get(t, f.srv, f.visitPage1)
	want(t, "visit page", body, "Heard during this visit: Northern Cardinal (this visit&#39;s bird), Carolina Wren, ")
	if _, heard, _ := strings.Cut(body, "Heard during this visit:"); strings.Contains(strings.SplitN(heard, "</p>", 2)[0], "Bunting") {
		t.Error("a bird heard a minute later is listed")
	}
	// A replay's visit borrows nothing from the live microphone.
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.replay}, "id": {"v1"}}.Encode())
	if strings.Contains(body, "Heard during") {
		t.Error("a replay's visit shows live sound")
	}
}

func TestTheSpeciesPageSaysHowOftenItWasHeard(t *testing.T) {
	f := newFixture(t)
	if _, body := get(t, f.srv, "/species?id=card"); strings.Contains(body, "Times heard") {
		t.Error("never heard, yet the page says so")
	}
	f.hear(t, f.r1, "card", time.Minute)
	f.hear(t, f.r2, "card", 4*time.Hour)
	// Nothing has counted yet, so only the sound is told.
	_, body := get(t, f.srv, "/species?id=card")
	want(t, "species page", body, "No visits yet.", "Times heard", `<dd class="heard">2</dd>`, "Heard &times; 2", "Wed 23 Dec 2026, 10:01 am", "Wed 23 Dec 2026, 2:00 pm")
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	_, body = get(t, f.srv, "/species?id=card")
	want(t, "species page with visits", body, "Days seen", "Times heard", "Last heard")
}

func TestTheFeederListKeepsHeardButNotSeenApart(t *testing.T) {
	f := newFixture(t)
	f.hear(t, f.r1, "card", time.Minute)
	f.hear(t, f.r1, "jay", time.Minute)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	_, check := get(t, f.srv, "/check")
	_, body := get(t, f.srv, "/list")
	want(t, "feeder list", body, `href="/species?id=jay"`, "1 species seen at this feeder, and 1 heard only.")
	if got := tileOf(t, body, "jay"); !strings.Contains(got, "Heard only") || !strings.Contains(got, `<span class="pill heard">heard &times; 1</span>`) || strings.Contains(got, "pill seen") {
		t.Errorf("the jay, heard only:\n%s", got)
	}
	if got := tileOf(t, body, "card"); strings.Contains(got, "Heard only") || !strings.Contains(got, "pill seen") || !strings.Contains(got, "pill heard") {
		t.Errorf("the cardinal, seen and heard:\n%s", got)
	}
	if strings.Contains(check, `name="species" value="jay"`) {
		t.Error("a heard bird made a card to check")
	}
	// Ruled out at the feeder, it is listed as heard no more.
	if err := f.st.SetFeeder("jay", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	if _, body = get(t, f.srv, "/list"); strings.Contains(body, "Heard only") || strings.Contains(body, `href="/species?id=jay"`) {
		t.Error("a ruled out species is listed as heard")
	}
}

type soundSetup struct {
	emptySetup
	view  SoundView
	on    *bool
	model *string
}

func (s soundSetup) Overview() Overview     { return Overview{Sound: s.view} }
func (s soundSetup) SetSound(on bool) error { *s.on = on; return nil }
func (s soundSetup) SetSoundModel(name string) error {
	if s.model != nil {
		*s.model = name
	}
	return nil
}

func TestTheSoundSwitch(t *testing.T) {
	f := newFixture(t)
	on := false
	v := SoundView{On: true, LeftOut: 3, Cameras: []SoundCamera{
		{Name: "Feeder", State: "listening", Windows: 120, WindowMS: 181.4},
		{Name: "Yard", State: "no sound", Why: "this camera sends no sound"},
		{Name: "Shed", State: "not listening", Why: "waiting for the camera's sound"}}}
	srv := httptest.NewServer((&Server{Store: f.st, Setup: soundSetup{view: v, on: &on}}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, "Listen for birds", `name="listen" value="on" checked`,
		"Feeder: listening. 120 windows of 5 seconds scored, 0 dropped, 181 ms each.", "Yard: this camera sends no sound.",
		"Shed: not listening, waiting for the camera&#39;s sound.", "never recorded here, or rare here this month and not clear enough: 3.")
	code, to, _ := post(t, srv, "/settings/sound", url.Values{"listen": {"on"}}, nil)
	if code != 303 || to != "/settings?done=sound" || !on {
		t.Errorf("on: %d %q %v", code, to, on)
	}
	if code, _, _ = post(t, srv, "/settings/sound", url.Values{}, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 || !on {
		t.Errorf("from another site: %d %v", code, on)
	}
	if code, _, _ = post(t, srv, "/settings/sound", url.Values{"listen": {"maybe"}}, nil); code != 400 || !on {
		t.Errorf("an odd choice: %d %v", code, on)
	}
	if code, to, _ = post(t, srv, "/settings/sound", url.Values{}, nil); code != 303 || to != "/settings?done=nosound" || on {
		t.Errorf("off: %d %q %v", code, to, on)
	}
}

func TestSettingsSayWhenTheSoundFilesAreMissing(t *testing.T) {
	got := strings.Join(soundLines(SoundView{On: true, Missing: true}), " ")
	if got != "Not listening: the sound files are not in the models folder." {
		t.Error(got)
	}
}

func TestTheSoundModelIsChosenOnSettings(t *testing.T) {
	f := newFixture(t)
	on, model := false, ""
	v := SoundView{On: true, Model: "birdnet3", Window: 3 * time.Second,
		Cameras: []SoundCamera{{Name: "Feeder", State: "listening", Windows: 2}}}
	srv := httptest.NewServer((&Server{Store: f.st, Setup: soundSetup{view: v, on: &on, model: &model}}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, `<option value="birdnet3" selected>`, "2 windows of 3 seconds scored")
	code, _, _ := post(t, srv, "/settings/sound", url.Values{"listen": {"on"}, "model": {"perch"}}, nil)
	if code != 303 || model != "perch" {
		t.Errorf("%d %q", code, model)
	}
	model = ""
	if code, _, _ := post(t, srv, "/settings/sound", url.Values{"listen": {"on"}, "model": {"x"}}, nil); code == 303 || model != "" {
		t.Errorf("an unknown model: %d %q", code, model)
	}
}

// tileOf is the tile of one species on a page.
func tileOf(t *testing.T, body, id string) string {
	t.Helper()
	at := strings.Index(body, `href="/species?id=`+id+`"><span class="name">`)
	if at < 0 {
		t.Fatalf("no tile of %s", id)
	}
	start := strings.LastIndex(body[:at], "<article")
	end := strings.Index(body[at:], "</article>")
	return body[start : at+end]
}

func TestTheFeederListFiltersSeenAndHeard(t *testing.T) {
	f := newFixture(t)
	f.hear(t, f.r1, "card", time.Minute)
	f.hear(t, f.r1, "jay", time.Minute)
	f.hear(t, f.r1, "jay", 2*time.Minute)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	_, all := get(t, f.srv, "/list")
	want(t, "all", all, `class="btn on" href="/list?sort=visits" aria-current="true">All</a>`, `href="/list?show=seen&amp;sort=visits">Seen</a>`,
		`href="/list?show=heard&amp;sort=visits">Heard</a>`, `href="/species?id=jay"><span class="name">`, `href="/species?id=card"><span class="name">`)
	_, seen := get(t, f.srv, "/list?show=seen")
	if strings.Contains(seen, `href="/species?id=jay"><span class="name">`) || !strings.Contains(seen, `href="/species?id=card"><span class="name">`) {
		t.Error("Seen shows a bird only heard, or leaves out one seen")
	}
	want(t, "seen", seen, `class="btn on" href="/list?show=seen&amp;sort=visits" aria-current="true">Seen</a>`, `<input type="hidden" name="show" value="seen">`)
	_, heard := get(t, f.srv, "/list?show=heard&sort=heard")
	want(t, "heard", heard, `href="/species?id=jay"><span class="name">`, `href="/species?id=card"><span class="name">`)
	if strings.Index(heard, "id=jay") > strings.Index(heard, "id=card") {
		t.Error("Most heard does not put the jay, heard twice, first")
	}
	// A filter that matches nothing says so.
	g := newFixture(t)
	g.hear(t, g.r1, "jay", time.Minute)
	_, none := get(t, g.srv, "/list?show=seen")
	want(t, "seen, with nothing seen", none, "No species is seen yet.")
}

func TestTheDayPageShowsBirdsOnlyHeardAsTiles(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	f.hear(t, f.r1, "card", 2*time.Hour)
	f.hear(t, f.r1, "jay", time.Hour)
	f.hear(t, f.r1, "jay", 3*time.Hour)
	// Held back by the rare-bird rule: it is in no tile and no number.
	if err := f.st.SaveHeard(f.r1, []store.Heard{{Camera: "feeder", Species: "rare", Start: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
		End: time.Date(2026, 12, 23, 12, 0, 5, 0, time.UTC), Held: true}}); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, f.srv, "/")
	want(t, "day", body, "Species today", `<span class="num">1</span><span class="lbl">Visits seen</span>`,
		`<span class="num">3</span><span class="lbl">Times heard</span>`, `<span class="num">2</span><span class="lbl">Species</span><span class="note">1 seen, 1 heard only</span>`,
		"Seen and heard by hour", `<i class="key heard"></i>Heard`, `class="heard"`)
	jay := tileOf(t, body, "jay")
	want(t, "jay tile", jay, "Heard only", `<span class="pill heard">heard &times; 2</span>`, "last heard 1:00 pm", `class="nopic"`)
	if strings.Contains(jay, "pill seen") {
		t.Error("a bird only heard has a seen pill")
	}
	card := tileOf(t, body, "card")
	want(t, "cardinal tile", card, `<span class="pill seen">seen &times; 1</span>`, `<span class="pill heard">heard &times; 1</span>`, `<img src="/media/`)
	if strings.Contains(card, "Heard only") || strings.Contains(body, "id=rare\"><span") {
		t.Error("the cardinal is marked heard only, or a held bird has a tile")
	}
	// A bird heard is still not a visit: nothing new to check.
	_, check := get(t, f.srv, "/check")
	if strings.Contains(check, `name="species" value="jay"`) {
		t.Error("a heard bird made a card to check")
	}
	// Ruled out, it is gone from the day.
	if err := f.st.SetFeeder("jay", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	if _, body = get(t, f.srv, "/"); strings.Contains(body, `href="/species?id=jay"`) {
		t.Error("a ruled out bird is shown as heard")
	}
}
