package web

import (
	"context"
	"image"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/keep"
)

type keepSetup struct {
	emptySetup
	days    *int
	unnamed *int
}

func (k keepSetup) Overview() Overview {
	o := Overview{KeepDays: *k.days}
	if k.unnamed != nil {
		o.KeepUnnamedDays = *k.unnamed
	}
	return o
}
func (k keepSetup) SetKeeping(days, unnamed int) error {
	*k.days = days
	if k.unnamed != nil {
		*k.unnamed = unnamed
	}
	return nil
}

func testCrop() *image.RGBA { return image.NewRGBA(image.Rect(0, 0, 16, 16)) }

var mediaLink = regexp.MustCompile(`(?:src|href)="(/media/[^"]+)"`)

func TestNoPageShowsABrokenPictureAfterClearing(t *testing.T) {
	f := newFixture(t)
	// A second, worse picture for one sighting of each kind, and everything
	// answered for the cardinal, so that clearing has something to take.
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	tr := core.Track{ID: 1, Camera: "feeder", Start: at, End: at.Add(9 * time.Second), Hits: 20, MaxScore: 0.9, Species: "card", P: 0.93}
	for i := range 3 {
		tr.Shots = append(tr.Shots, core.Shot{Time: at.Add(time.Duration(i+1) * time.Second), Quality: 1 - float64(i)/10, Crop: testCrop()})
	}
	if err := f.st.SaveTrack(f.r1, tr, ""); err != nil {
		t.Fatal(err)
	}
	// Cardinals before and after it: the first and newest keep everything.
	for i, when := range []time.Time{at.Add(-time.Hour), at.Add(time.Hour)} {
		other := tr
		other.ID, other.Start, other.End, other.Shots = int64(50+i), when, when.Add(time.Second), []core.Shot{{Time: when, Quality: 1, Crop: testCrop()}}
		if err := f.st.SaveTrack(f.r1, other, ""); err != nil {
			t.Fatal(err)
		}
		v := core.Visit{ID: "other" + string(rune('a'+i)), Camera: "feeder", Species: "card", P: 0.9, Start: other.Start, End: other.End, Count: 1, Tracks: []int64{other.ID}, Best: other.Shots[0]}
		if err := f.st.SaveVisit(f.r1, v, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.SetFeeder("card", "yes"); err != nil {
		t.Fatal(err)
	}
	c, err := f.st.ClearOldPictures(context.Background(), at.AddDate(0, 0, 30))
	if err != nil || c.Pictures == 0 {
		t.Fatalf("cleared %+v, %v", c, err)
	}
	replay := url.Values{"run": {f.replay}, "day": {"2026-12-23"}}.Encode()
	pages := []string{"/?day=2026-12-23", "/?" + replay, "/check", "/list", "/loose?day=2026-12-23", "/loose?" + replay, "/runs"}
	for _, v := range [][2]string{{f.r1, "v1"}, {f.r1, "v2"}, {f.r2, "v1"}, {f.r2, "v2"}, {f.replay, "v1"}} {
		pages = append(pages, "/visit?"+url.Values{"run": {v[0]}, "id": {v[1]}}.Encode())
	}
	seen := 0
	for _, p := range pages {
		code, body := get(t, f.srv, p)
		if code != 200 {
			t.Fatalf("%s: %d", p, code)
		}
		want(t, p, body)
		for _, m := range mediaLink.FindAllStringSubmatch(body, -1) {
			seen++
			if code, _ := get(t, f.srv, m[1]); code != 200 {
				t.Errorf("%s shows %s, which gives %d", p, m[1], code)
			}
		}
	}
	if seen == 0 {
		t.Error("no page showed any picture")
	}
}

func TestTheKeepingSettingIsShownAndSaved(t *testing.T) {
	f := newFixture(t)
	days, unnamed := 0, 0
	srv := httptest.NewServer((&Server{Store: f.st, Setup: keepSetup{days: &days, unnamed: &unnamed}, Pictures: keep.NewMeter(f.st.MediaDir())}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, "<h2>Keeping</h2>", `<option value="0" selected>Keep everything</option>`,
		"each visit's best picture is kept unless", "Keep pictures of birds that were not named for",
		`<option value="0" selected>Same as other pictures</option>`, `<option value="1">1 day</option>`, "Pictures use under 1 MB now.")

	code, to, _ := post(t, srv, "/settings/keeping", url.Values{"days": {"14"}, "unnamed": {"0"}}, nil)
	if code != 303 || to != "/settings?done=keeping" || days != 14 {
		t.Errorf("save: %d %s, days %d", code, to, days)
	}
	_, body = get(t, srv, to)
	want(t, "saved", body, "Older pictures are cleared within an hour.", `<option value="14" selected>14 days</option>`)
	if code, to, _ = post(t, srv, "/settings/keeping", url.Values{"days": {"0"}, "unnamed": {"3"}}, nil); code != 303 || to != "/settings?done=keeping" || unnamed != 3 {
		t.Errorf("save the unnamed choice: %d %s %d", code, to, unnamed)
	}
	_, body = get(t, srv, "/settings")
	want(t, "unnamed saved", body, `<option value="3" selected>3 days</option>`)
	if code, to, _ = post(t, srv, "/settings/keeping", url.Values{"days": {"0"}, "unnamed": {"0"}}, nil); to != "/settings?done=keepall" {
		t.Errorf("keep all: %d %s", code, to)
	}
	days = 45 // written by hand in the file
	_, body = get(t, srv, "/settings")
	want(t, "hand-written value", body, `<option value="45" selected>45 days</option>`)

	if code, _, _ = post(t, srv, "/settings/keeping", url.Values{"days": {"soon"}, "unnamed": {"0"}}, nil); code != 400 || days != 45 {
		t.Errorf("a word for a number: %d, days %d", code, days)
	}
	for _, hdr := range []map[string]string{{"Origin": "http://elsewhere.example"}, {"Accept": "*/*"}} {
		if code, _, _ = post(t, srv, "/settings/keeping", url.Values{"days": {"1"}, "unnamed": {"0"}}, hdr); code != 403 || days != 45 {
			t.Errorf("a post from elsewhere %v: %d, days %d", hdr, code, days)
		}
	}
	if code, _, _ = post(t, f.srv, "/settings/keeping", url.Values{"days": {"1"}, "unnamed": {"0"}}, nil); code != 404 {
		t.Errorf("a copy with no setup took the post: %d", code)
	}
	if strings.Contains(body, "could not be finished") {
		t.Error("the page was cut short")
	}
}
