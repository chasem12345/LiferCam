package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

// feedOf is the day page's feed, its list alone.
func feedOf(t *testing.T, body string) string {
	t.Helper()
	_, after, ok := strings.Cut(body, `<ul class="visits feed">`)
	if !ok {
		return ""
	}
	part, _, _ := strings.Cut(after, "</ul>")
	return part
}

func TestTheDayFeedPutsVisitsAndSoundsTogetherNewestFirst(t *testing.T) {
	f := newFixture(t)
	if err := f.st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	jay := f.record(t, f.r1, "jay", time.Hour) // 11:00, with its recording; no answer
	f.hear(t, f.r1, "card", 2*time.Hour)       // 12:00, no recording kept
	cards, err := f.st.HeardRuns("", time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 23, 12, 0, 1, 0, time.UTC))
	if err != nil || len(cards) != 1 {
		t.Fatal(cards, err)
	}
	jayID, cardID := strconv.FormatInt(jay.ID, 10), strconv.FormatInt(cards[0].ID, 10)

	_, body := get(t, f.srv, "/")
	feed := feedOf(t, body)
	want(t, "feed", body, "Seen and heard, newest first", `class="btn on" href="/" aria-current="true">All</a>`,
		`href="/?show=seen">Seen</a>`, `href="/?show=heard">Heard</a>`)
	// The visits are at 10:00, 10:01, 14:00 and 14:01.
	order := []string{`id=v2&amp;run=` + url.QueryEscape(f.r2), `id=v1&amp;run=` + url.QueryEscape(f.r2), `id="h` + cardID + `"`, `id="h` + jayID + `"`,
		`id=v2&amp;run=` + url.QueryEscape(f.r1), `id=v1&amp;run=` + url.QueryEscape(f.r1)}
	at := -1
	for _, o := range order {
		i := strings.Index(feed, o)
		if i <= at {
			t.Fatalf("the feed is not newest first at %s:\n%s", o, feed)
		}
		at = i
	}
	jayCard := feed[strings.Index(feed, `id="h`+jayID+`"`) : strings.Index(feed, `id="h`+jayID+`"`)+2000]
	want(t, "the jay's card", jayCard, "Blue Jay", `<span class="pill heard">heard</span>`, "waiting for your yes", "80% sure · feeder", "11:00 am", "5 s",
		`class="spec" src="/media/`, `<audio controls preload="none" src="/heard/sound?n=`+jayID+`"`, `href="/heard/sound?n=`+jayID+`&amp;raw=1&amp;save=1">Save</a>`,
		`action="/heard/notbird"`, `action="/heard/never"`, `href="/species?id=jay"`)
	cardCard := feed[strings.Index(feed, `id="h`+cardID+`"`):]
	if c, _, _ := strings.Cut(cardCard, "</li>"); strings.Contains(c, "waiting") || !strings.Contains(c, "No recording is kept for this one.") {
		t.Errorf("the cardinal's sound counts and has no recording:\n%s", c)
	}
	// The page plays sounds, so it reloads itself only while none plays.
	if strings.Contains(body, `http-equiv="refresh"`) || !strings.Contains(body, "location.reload()") {
		t.Error("the live day page with sounds reloads itself in the middle of one")
	}

	_, heard := get(t, f.srv, "/?show=heard")
	if feed = feedOf(t, heard); strings.Contains(feed, "/visit?") || !strings.Contains(feed, `id="h`+jayID+`"`) {
		t.Errorf("Heard shows a visit, or no sound:\n%s", feed)
	}
	want(t, "heard chip", heard, `class="btn on" href="/?show=heard" aria-current="true">Heard</a>`)
	_, seen := get(t, f.srv, "/?show=seen")
	if feed = feedOf(t, seen); strings.Contains(feed, `class="hcard`) || !strings.Contains(feed, "/visit?") {
		t.Errorf("Seen shows a sound, or no visit:\n%s", feed)
	}
	// The filters narrow the sounds as they do the visits; the chip stays.
	_, only := get(t, f.srv, "/?species=card&show=heard")
	if feed = feedOf(t, only); strings.Contains(feed, `id="h`+jayID+`"`) || !strings.Contains(feed, `id="h`+cardID+`"`) {
		t.Errorf("a filter by species left a sound of another:\n%s", feed)
	}
	want(t, "filtered", only, `<input type="hidden" name="show" value="heard">`, `href="/?species=card">All</a>`)
	if _, none := get(t, f.srv, "/?show=heard&area=none"); feedOf(t, none) != "" || !strings.Contains(none, "Nothing heard on this day matches.") {
		t.Error("a sound has an area")
	}

	// Not this bird, from the feed: it goes to the sounds taken out, to be put back.
	code, loc, _ := post(t, f.srv, "/heard/notbird", url.Values{"id": {jayID}, "next": {"/?day=2026-12-23"}}, nil)
	if code != http.StatusSeeOther || !strings.Contains(loc, "notheard="+jayID) {
		t.Fatalf("not this bird: %d %s", code, loc)
	}
	_, body = get(t, f.srv, "/?day=2026-12-23")
	want(t, "taken out", body, "Sounds taken out (1)", `action="/heard/putback"`, "you said not this bird")
	if strings.Contains(feedOf(t, body), `id="h`+jayID+`"`) {
		t.Error("a sound taken out is still in the feed")
	}
}

func TestASpeciesFirstHeardWaitsOnCheckWithItsSounds(t *testing.T) {
	f := newFixture(t)
	a := f.record(t, f.r1, "jay", time.Hour)
	f.record(t, f.r1, "jay", 2*time.Hour)
	f.hear(t, f.r1, "jay", 3*time.Hour)
	_, body := get(t, f.srv, "/check")
	want(t, "check", body, "New to this feeder, heard", "Blue Jay?", `name="kind" value="heard"`, "heard 3 times, not seen",
		`<audio controls preload="none" src="/heard/sound?n=`+strconv.FormatInt(a.ID, 10)+`"`, `class="spec"`,
		"Yes, it comes here", "Not this bird: take its sounds out", "Never name Blue Jay here")
	_, day := get(t, f.srv, "/")
	want(t, "day banner", day, "species new to the feeder")

	// Yes: it counts, and the answer can be undone.
	code, loc, _ := post(t, f.srv, "/check/yes", url.Values{"species": {"jay"}, "kind": {"heard"}, "next": {"/check"}}, nil)
	if code != http.StatusSeeOther {
		t.Fatalf("yes: %d", code)
	}
	if fe, _ := f.st.Feeder(); fe["jay"].Answer != store.AnswerYes {
		t.Error("the yes was not kept")
	}
	if _, body = get(t, f.srv, "/check"); strings.Contains(body, `name="species" value="jay"`) {
		t.Error("the jay still waits after the yes")
	}
	u, _ := url.Parse(loc)
	if code, _, _ = post(t, f.srv, "/check/undo", url.Values{"id": {u.Query().Get("undo")}, "next": {"/check"}}, nil); code != http.StatusSeeOther {
		t.Fatalf("undo: %d", code)
	}
	if fe, _ := f.st.Feeder(); fe["jay"].Answer != "" {
		t.Error("undo left the answer")
	}

	// No: its sounds are taken out, all of them, and that too can be undone.
	code, loc, _ = post(t, f.srv, "/check/no", url.Values{"species": {"jay"}, "kind": {"heard"}, "next": {"/check"}}, nil)
	if code != http.StatusSeeOther {
		t.Fatalf("no: %d", code)
	}
	if _, ok, _ := f.st.HeardOf("jay"); ok {
		t.Error("the jay's sounds are still detections")
	}
	_, body = get(t, f.srv, loc[strings.Index(loc, "/check"):])
	want(t, "after no", body, "Took out 3 sounds of Blue Jay: not this bird.")
	if strings.Contains(body, `name="species" value="jay"`) {
		t.Error("the jay still waits after the no")
	}
	u, _ = url.Parse(loc)
	code, loc, _ = post(t, f.srv, "/check/undo", url.Values{"id": {u.Query().Get("undo")}, "next": {"/check"}}, nil)
	if code != http.StatusSeeOther {
		t.Fatalf("undo: %d", code)
	}
	if h, ok, _ := f.st.HeardOf("jay"); !ok || h.Times != 3 {
		t.Errorf("undo did not put the sounds back: %+v", h)
	}
	_, body = get(t, f.srv, loc[strings.Index(loc, "/check"):])
	want(t, "after undo", body, "3 sounds are back as before.", `name="species" value="jay"`)

	// No with Never rules it out.
	if code, _, _ = post(t, f.srv, "/check/no", url.Values{"species": {"jay"}, "kind": {"heard"}, "never": {"1"}, "next": {"/check"}}, nil); code != http.StatusSeeOther {
		t.Fatalf("no and never: %d", code)
	}
	if fe, _ := f.st.Feeder(); fe["jay"].Answer != store.AnswerNever {
		t.Error("never was not kept")
	}
}

func TestASpeciesSeenAndHeardHasOneCardWithBoth(t *testing.T) {
	f := newFixture(t)
	f.record(t, f.r1, "wren", time.Hour) // the wren's visit at 14:00 waits too
	_, body := get(t, f.srv, "/check")
	if n := strings.Count(body, `name="species" value="wren"><input type="hidden" name="kind"`); n != 2 { // Yes and No of one card
		t.Errorf("%d forms for the wren", n)
	}
	want(t, "check", body, `value="wren"><input type="hidden" name="kind" value="new"`, "1 visit, heard once", `<audio controls preload="none"`,
		"Its sounds keep waiting for their own answer, unless you tick Never.")
	if strings.Contains(body, `value="wren"><input type="hidden" name="kind" value="heard"`) {
		t.Error("the wren has a second card for its sound")
	}
	// One yes counts both.
	if code, _, _ := post(t, f.srv, "/check/yes", url.Values{"species": {"wren"}, "kind": {"new"}, "next": {"/check"}}, nil); code != http.StatusSeeOther {
		t.Fatal(code)
	}
	if h, _, _ := f.st.HeardOf("wren"); !h.Counted {
		t.Error("the wren's sound does not count after the yes")
	}
}
