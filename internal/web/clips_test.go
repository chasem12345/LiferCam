package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAVisitShowsItsClipOnlyWhenItHasOne(t *testing.T) {
	f := newFixture(t)
	page := "/visit?" + url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()
	_, body := get(t, f.srv, page)
	if strings.Contains(body, "<video") || strings.Contains(body, "Save the clip") {
		t.Error("a visit with no clip shows one")
	}
	src := filepath.Join(t.TempDir(), "c.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, err := f.st.SaveClip(f.r1, "v1", src)
	if err != nil {
		t.Fatal(err)
	}
	_, body = get(t, f.srv, page)
	want(t, "visit with a clip", body, `controls preload="none" playsinline poster="/media/`, `src="/media/`+rel+`"`,
		`download>Save the clip</a>`, "This browser cannot play the camera")
	if strings.Index(body, "<video") > strings.Index(body, `<img class="hero"`) {
		t.Error("the clip is not above the pictures")
	}
	// The browser asks for parts of it.
	req, _ := http.NewRequest("GET", f.srv.URL+"/media/"+rel, nil)
	req.Header.Set("Range", "bytes=2-4")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 206 || res.Header.Get("Content-Type") != "video/mp4" {
		t.Errorf("a part of the clip: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

type clipSetup struct {
	emptySetup
	on    *bool
	maxGB *float64
	days  *int
}

func (c clipSetup) Overview() Overview {
	return Overview{Clips: *c.on, ClipMaxGB: *c.maxGB, ClipDays: *c.days}
}
func (c clipSetup) SetClips(on bool, maxGB float64, days int, _ *string) error {
	*c.on, *c.maxGB, *c.days = on, maxGB, days
	return nil
}

func TestTheClipSettingsAreShownAndSaved(t *testing.T) {
	f := newFixture(t)
	on, maxGB, days := false, 20.0, 0
	srv := httptest.NewServer((&Server{Store: f.st, Setup: clipSetup{on: &on, maxGB: &maxGB, days: &days}}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, `name="clips" value="on">`, "Save a video clip of each visit", `<option value="20" selected>20 GB</option>`,
		`<option value="0" selected>No limit</option>`, "Clips use 0 MB now.")

	code, to, _ := post(t, srv, "/settings/clips", url.Values{"clips": {"on"}, "room": {"50"}, "clipdays": {"7"}}, nil)
	if code != 303 || to != "/settings?done=clips" || !on || maxGB != 50 || days != 7 {
		t.Errorf("save: %d %s, %v %v %d", code, to, on, maxGB, days)
	}
	_, body = get(t, srv, to)
	want(t, "saved", body, "New visits get a clip.", `value="on" checked>`, `<option value="50" selected>50 GB</option>`, `<option value="7" selected>7 days</option>`)

	for _, bad := range []url.Values{{"room": {"lots"}, "clipdays": {"7"}}, {"room": {"5"}, "clipdays": {"x"}}, {"clips": {"yes"}, "room": {"5"}, "clipdays": {"3"}}} {
		if code, _, _ = post(t, srv, "/settings/clips", bad, nil); code != 400 || maxGB != 50 || !on {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if code, _, _ = post(t, srv, "/settings/clips", url.Values{"room": {"5"}, "clipdays": {"3"}}, map[string]string{"Origin": "http://elsewhere.example"}); code != 403 || maxGB != 50 {
		t.Errorf("a post from elsewhere: %d", code)
	}
	// A switch that is off is not sent at all.
	code, to, _ = post(t, srv, "/settings/clips", url.Values{"room": {"50"}, "clipdays": {"7"}}, nil)
	if code != 303 || to != "/settings?done=noclips" || on {
		t.Errorf("off: %d %s %v", code, to, on)
	}
}
