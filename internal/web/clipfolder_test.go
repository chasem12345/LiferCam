package web

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestAClipInTheClipFolderPlaysUntilTheFolderGoes(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	f.st.SetClipFolder(dir)
	src := filepath.Join(t.TempDir(), "c.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, err := f.st.SaveClip(f.r1, "v1", src)
	if err != nil {
		t.Fatal(err)
	}
	// The setting changes; the clip is where it was.
	f.st.SetClipFolder("")
	part := func() (int, string, string) {
		req, _ := http.NewRequest("GET", f.srv.URL+"/media/"+rel, nil)
		req.Header.Set("Range", "bytes=2-4")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), string(body)
	}
	if code, kind, body := part(); code != 206 || kind != "video/mp4" || body != "234" {
		t.Errorf("a part of the clip: %d %q %q", code, kind, body)
	}
	// Only clips the database knows are given out of that folder.
	if err := os.WriteFile(filepath.Join(dir, "other.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, f.srv, "/media/other.mp4"); code != 404 {
		t.Errorf("a file that is no clip: %d", code)
	}
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := part(); code != 404 {
		t.Errorf("with the folder away: %d", code)
	}
	if code, _ := get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode()); code != 200 {
		t.Errorf("the visit's page: %d", code)
	}
}
