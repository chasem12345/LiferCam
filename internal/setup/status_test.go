package setup

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"lifercam/internal/box"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/homeassistant"
	"lifercam/internal/keep"
	"lifercam/internal/listen"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

// Every secret a settings file can hold, and where the feeder is.
const statusSettings = `{
  "latitude": 36.15412, "longitude": -95.99277, "country": "US", "state": "US-OK",
  "keepPictureDays": 30, "clipMaxGB": 10, "keepClipDays": 7,
  "mqtt": {"on": true, "host": "broker-secret.lan", "user": "mqttuser", "password": "mqtt-hunter2"},
  "cameras": [
    {"name": "Feeder", "url": "rtsp://camuser:cam-hunter2@10.11.12.13/small", "largeUrl": "rtsp://camuser:cam-hunter2@10.11.12.13/large"},
    {"name": "Yard", "url": "rtsp://10.11.12.14/s?password=query-hunter2"}
  ]
}`

var statusSecrets = []string{"hunter2", "camuser", "mqttuser", "10.11.12", "broker-secret", "rtsp://", "36.15", "95.99"}

func TestTheStatusAddressSaysHowTheBoxIsDoingAndHoldsNoSecret(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)
	r := newRig(t)
	if err := os.WriteFile(r.path, []byte(statusSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(r.path, false)
	if err != nil {
		t.Fatal(err)
	}
	bx := &fakeBox{health: []box.Health{
		{Name: "Feeder", State: box.Watching, LastFrame: now.Add(-time.Second), Rate: 4.96, Dropped: 3, Restarts: 2,
			Sound: &listen.Health{State: listen.Listening}},
		{Name: "Yard", State: box.NoPicture},
	}}
	// The broker's problem could quote the user name: it must stay off.
	ha := &fakeHass{status: homeassistant.Status{On: true, Connected: true, Since: now.Add(-time.Hour), Problem: "mqttuser was refused"}}
	ears := &fakeSound{}
	sup := New(Options{Path: r.path, Config: cfg, Box: bx, Place: r.place, Sound: ears, HomeAssistant: ha, Log: quiet})

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	addVisitsToday(t, st, now)
	meter := keep.NewMeter(st.MediaDir())
	meter.Used()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: sup, Pictures: meter, Loc: time.UTC, Now: func() time.Time { return now },
		Version: "9.9", Started: now.Add(-2 * time.Hour), Health: func() any { return bx.Health() }}).Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/status.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	t.Logf("%s", body)
	for _, secret := range statusSecrets {
		if strings.Contains(string(body), secret) {
			t.Errorf("status.json holds %q:\n%s", secret, body)
		}
	}
	var got struct {
		Version, Started string
		Cameras          []struct {
			Name, State, LastPicture  string
			Connected                 bool
			PicturesPerSecond         float64
			FramesDropped, Reconnects int
		}
		Listening struct {
			On, Working bool
			Problem     string
		}
		Today struct {
			Date                          string
			Visits, Species, SpeciesHeard int
		}
		Room struct {
			PictureBytes, ClipBytes, SoundBytes *int64
			DatabaseBytes                       int64
			Limits                              struct {
				ClipAndSoundBytes                         int64
				ClipDays, PictureDays, UnnamedPictureDays int
			}
		}
		HomeAssistant struct {
			Connected bool
			Since     string
		}
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != "9.9" || got.Started != "2026-12-25T13:00:00Z" {
		t.Errorf("version %q, started %q", got.Version, got.Started)
	}
	if len(got.Cameras) != 2 {
		t.Fatalf("cameras: %s", body)
	}
	if c := got.Cameras[0]; c.Name != "Feeder" || !c.Connected || c.State != "connected" || c.PicturesPerSecond != 5 ||
		c.FramesDropped != 3 || c.Reconnects != 2 || c.LastPicture != "2026-12-25T14:59:59Z" {
		t.Errorf("the feeder: %+v", c)
	}
	if c := got.Cameras[1]; c.Connected || c.State != "not connected" || c.LastPicture != "" {
		t.Errorf("the yard: %+v", c)
	}
	if l := got.Listening; !l.On || !l.Working || l.Problem != "" {
		t.Errorf("listening: %+v", l)
	}
	if d := got.Today; d.Date != "2026-12-25" || d.Visits != 2 || d.Species != 1 || d.SpeciesHeard != 1 {
		t.Errorf("today: %+v", d)
	}
	if m := got.Room; m.PictureBytes == nil || *m.PictureBytes <= 0 || m.ClipBytes == nil || m.SoundBytes == nil || m.DatabaseBytes <= 0 ||
		m.Limits.ClipAndSoundBytes != 10e9 || m.Limits.ClipDays != 7 || m.Limits.PictureDays != 30 {
		t.Errorf("room: %s", body)
	}
	if h := got.HomeAssistant; !h.Connected || h.Since != "2026-12-25T14:00:00Z" {
		t.Errorf("Home Assistant: %+v", h)
	}
}

// addVisitsToday files two visits of one species, which the owner has said yes
// to, and one bird of it heard.
func addVisitsToday(t *testing.T, st *store.Store, now time.Time) {
	t.Helper()
	run := store.NewRunID(now.Add(-time.Hour), "live")
	if err := st.BeginRun(store.Run{ID: run, Started: now.Add(-time.Hour), Mode: "live", Source: "Feeder"}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		at := now.Add(-time.Duration(i+1) * time.Minute)
		tr := core.Track{ID: int64(i + 1), Camera: "Feeder", Start: at, End: at.Add(5 * time.Second), Hits: 9, Species: "card", P: 0.9,
			Shots: []core.Shot{{Time: at, FrameW: 100, FrameH: 100, Crop: image.NewRGBA(image.Rect(0, 0, 16, 16))}}}
		if err := st.SaveTrack(run, tr, ""); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveVisit(run, core.Visit{ID: "v" + string(rune('a'+i)), Camera: "Feeder", Species: "card", P: 0.9,
			Start: at, End: tr.End, Count: 1, Tracks: []int64{tr.ID}, Best: tr.Shots[0]}, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetFeeder("card", store.AnswerYes); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveHeard(run, []store.Heard{{Camera: "Feeder", Species: "card", Start: now.Add(-time.Minute), End: now, P: 0.8, Windows: 2}}); err != nil {
		t.Fatal(err)
	}
}
