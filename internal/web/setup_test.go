package web

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"lifercam/internal/store"
)

type emptySetup struct{ Setup }

func (emptySetup) HasCamera() bool            { return false }
func (emptySetup) NameMin() float64           { return 0.5 }
func (emptySetup) Overview() Overview         { return Overview{} }
func (emptySetup) Unboxed() []string          { return nil }
func (emptySetup) CameraHasLarge(string) bool { return false }
func (emptySetup) Test(context.Context, CameraInput) string {
	return ""
}

func TestAFirstStartPointsAtSettings(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&Server{Store: st, Setup: emptySetup{}}).Handler())
	defer srv.Close()
	_, body := get(t, srv, "/")
	want(t, "first day page", body, "No camera yet", `href="/settings"`, "Open Settings</a>")
	_, body = get(t, srv, "/settings")
	want(t, "settings", body, "No camera yet. Add one", "Add a camera", "Somewhere else", "Always on", "90%", "2 minutes")
}

func TestACopyThatOnlyShowsHasNothingToSetUp(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/settings", "/settings/camera"} {
		code, body := get(t, f.srv, p)
		if code != 200 || !strings.Contains(body, "only shows earlier days") || strings.Contains(body, "<form") {
			t.Errorf("%s: %d\n%s", p, code, body)
		}
	}
	for _, p := range []string{"/settings/place", "/settings/camera/test", "/settings/camera/remove"} {
		if code, _, _ := post(t, f.srv, p, nil, nil); code != 404 {
			t.Errorf("POST %s: %d", p, code)
		}
	}
	if _, body := get(t, f.srv, "/"); strings.Contains(body, "No camera yet") {
		t.Error("an old day offers to add a camera")
	}
}
