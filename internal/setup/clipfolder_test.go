package setup

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lifercam/internal/config"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

type page struct {
	t   *testing.T
	url string
}

func (p page) get(path string) (int, string) {
	p.t.Helper()
	resp, err := http.Get(p.url + path)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// save posts the clips form and returns the answer's code and text.
func (p page) save(folder string) (int, string) {
	p.t.Helper()
	form := url.Values{"clips": {"on"}, "room": {"20"}, "clipdays": {"0"}, "folder": {folder}}
	req, err := http.NewRequest("POST", p.url+"/settings/clips", strings.NewReader(form.Encode()))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", p.url)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func clipPage(t *testing.T, flag string) (*rig, *store.Store, page) {
	t.Helper()
	r := newRig(t)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.SetLog(quiet)
	cfg, err := config.Load(r.path, true)
	if err != nil {
		t.Fatal(err)
	}
	r.s = New(Options{Path: r.path, Config: cfg, Box: r.box, Place: r.place, Prober: r.probe, Log: quiet,
		ClipStore: st, ClipFolderFlag: flag})
	st.SetClipFolder(flag)
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	t.Cleanup(srv.Close)
	return r, st, page{t, srv.URL}
}

func TestTheFolderForClipsIsCheckedAndSaved(t *testing.T) {
	r, st, p := clipPage(t, "")
	dir := t.TempDir()
	_, body := p.get("/settings")
	if !strings.Contains(body, "Folder for clips (leave empty to keep them with the pictures)") || !strings.Contains(body, `name="folder" value=""`) {
		t.Error("the field is not there")
	}

	if code, _ := p.save(" " + dir + " "); code != 303 {
		t.Fatalf("a good folder: %d", code)
	}
	if st.ClipFolder() != dir || r.saved(t).ClipFolder != dir {
		t.Errorf("in force %q, saved %q", st.ClipFolder(), r.saved(t).ClipFolder)
	}
	_, body = p.get("/settings")
	if !strings.Contains(body, `name="folder" value="`+dir+`"`) || strings.Contains(body, "cannot reach that folder") {
		t.Error("the saved folder is not shown as usable")
	}

	for folder, says := range map[string]string{
		filepath.Join(dir, "absent"): "That folder is not there",
		"some/relative/path":         "whole path",
	} {
		code, body := p.save(folder)
		if code != 400 || !strings.Contains(body, says) {
			t.Errorf("%s: %d, wanted %q", folder, code, says)
		}
		if st.ClipFolder() != dir || r.saved(t).ClipFolder != dir {
			t.Errorf("%s changed the setting", folder)
		}
	}

	// The room left there is told beside the other figures.
	var got struct{ Room map[string]any }
	_, body = p.get("/status.json")
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Room["clipFreeBytes"] == nil {
		t.Errorf("status: %v %s", err, body)
	}
	if strings.Contains(body, dir) {
		t.Error("status.json names the folder")
	}

	// A folder in use that goes away does not stop the other settings.
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	if code, _ := p.save(dir); code != 303 {
		t.Errorf("saving while away: %d", code)
	}
	_, body = p.get("/settings")
	if !strings.Contains(body, "cannot reach that folder") {
		t.Error("the page does not say the folder is away")
	}
	_, body = p.get("/status.json")
	if strings.Contains(body, "clipFreeBytes") {
		t.Error("room is told for a folder that is away")
	}

	if code, _ := p.save(""); code != 303 || st.ClipFolder() != "" || r.saved(t).ClipFolder != "" {
		t.Errorf("emptying it: %d %q", code, st.ClipFolder())
	}
}

func TestAFolderFromTheCommandLineCannotBeChangedOnThePage(t *testing.T) {
	flag := t.TempDir()
	r, st, p := clipPage(t, flag)
	_, body := p.get("/settings")
	if strings.Contains(body, `name="folder"`) || !strings.Contains(body, "-clip-folder") {
		t.Error("the folder looks changeable")
	}
	if code, _ := p.save(t.TempDir()); code != 303 || st.ClipFolder() != flag || r.saved(t).ClipFolder != "" {
		t.Errorf("after a save: %d %q %q", code, st.ClipFolder(), r.saved(t).ClipFolder)
	}
}
