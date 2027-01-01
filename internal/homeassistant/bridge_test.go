package homeassistant

import (
	"bytes"
	"encoding/json"
	"image"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/mqtt/mqtttest"
	"lifercam/internal/stats"
	"lifercam/internal/store"
)

type words map[string]string

func (w words) Common(id string) string     { return w[id] }
func (w words) Scientific(id string) string { return "Sci " + w[id] }

var birds = words{"card": "Northern Cardinal", "wren": "Carolina Wren", "jay": "Blue Jay"}

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *safeBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	t      *testing.T
	st     *store.Store
	run    string
	broker *mqtttest.Broker
	bridge *Bridge
	dir    string
	log    *safeBuffer
	n      int64

	mu      sync.Mutex
	cameras []Camera
	ahead   time.Duration // how far the clock has moved past noon
}

func (r *rig) wait(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ahead += d
}

const password = "hunter2secret"

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := &rig{t: t, st: st, dir: dir, broker: mqtttest.New(t), log: &safeBuffer{},
		cameras: []Camera{{Name: "Back yard", Watching: true}}}
	r.run = store.NewRunID(noon.Add(-time.Hour), "live")
	if err := st.BeginRun(store.Run{ID: r.run, Started: noon.Add(-time.Hour), Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	r.start()
	return r
}

func (r *rig) start() {
	r.bridge = New(Options{Store: r.st, Names: birds, DataDir: r.dir, Loc: time.UTC,
		Now: func() time.Time {
			r.mu.Lock()
			defer r.mu.Unlock()
			return noon.Add(r.ahead)
		},
		Log: slog.New(slog.NewTextHandler(r.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Cameras: func() []Camera {
			r.mu.Lock()
			defer r.mu.Unlock()
			return slices.Clone(r.cameras)
		},
		Refresh: 50 * time.Millisecond, CameraEvery: 10 * time.Millisecond, MinGap: 10 * time.Millisecond,
		Backoff: 10 * time.Millisecond, BirthDelay: 10 * time.Millisecond})
	r.t.Cleanup(r.bridge.Close)
}

func (r *rig) settings() config.MQTT {
	return config.MQTT{On: true, Host: "127.0.0.1", Port: r.broker.Port(), User: "cam", Password: password,
		Prefix: "homeassistant", PageURL: "http://192.168.1.20:8090"}
}

// visit saves one closed visit and returns it.
func (r *rig) visit(run, species string, at time.Time) core.Visit {
	r.t.Helper()
	r.n++
	tr := core.Track{ID: r.n, Camera: "Back yard", Start: at, End: at.Add(9 * time.Second), Hits: 20, MaxScore: 0.9, Species: species, P: 0.9,
		Shots: []core.Shot{{Time: at.Add(time.Second), Quality: 1, Crop: image.NewRGBA(image.Rect(0, 0, 16, 16))}}}
	if err := r.st.SaveTrack(run, tr, ""); err != nil {
		r.t.Fatal(err)
	}
	v := core.Visit{ID: "v" + string(rune('a'+r.n)), Camera: "Back yard", Species: species, P: 0.9, Start: tr.Start, End: tr.End,
		Count: 1, Tracks: []int64{tr.ID}, Best: tr.Shots[0]}
	if err := r.st.SaveVisit(run, v, true); err != nil {
		r.t.Fatal(err)
	}
	return v
}

func (r *rig) yes(species string) {
	r.t.Helper()
	if err := r.st.SetFeeder(species, store.AnswerYes); err != nil {
		r.t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func (r *rig) box() string {
	r.t.Helper()
	id, err := loadIdentity(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return id.BoxID
}

func (r *rig) kept(key string) map[string]any {
	topic := "lifercam/" + r.box() + "/" + key
	p, ok := r.broker.Retained(topic)
	if !ok {
		return nil
	}
	out := map[string]any{}
	json.Unmarshal([]byte(p), &out)
	return out
}

type described struct {
	Device struct {
		Identifiers []string `json:"identifiers"`
		Name        string   `json:"name"`
		URL         string   `json:"configuration_url"`
	} `json:"device"`
	Origin struct {
		Name string `json:"name"`
	} `json:"origin"`
	Availability string                    `json:"availability_topic"`
	Components   map[string]map[string]any `json:"components"`
}

func (r *rig) discovery() (d described) {
	p, ok := r.broker.Retained("homeassistant/device/" + r.box() + "/config")
	if ok {
		if err := json.Unmarshal([]byte(p), &d); err != nil {
			r.t.Fatal(err)
		}
	}
	return d
}

func (r *rig) up() {
	r.t.Helper()
	eventually(r.t, "online", func() bool {
		if _, err := os.Stat(filepath.Join(r.dir, identityFile)); err != nil {
			return false
		}
		p, _ := r.broker.Retained("lifercam/" + r.box() + "/status")
		return p == "online"
	})
}

func TestNothingIsSentUntilItIsTurnedOn(t *testing.T) {
	r := newRig(t)
	cfg := r.settings()
	cfg.On = false
	r.bridge.Apply(cfg)
	r.bridge.Visit(r.run, r.visit(r.run, "card", noon))
	time.Sleep(100 * time.Millisecond)
	if n := len(r.broker.Connects()); n != 0 {
		t.Errorf("%d connections", n)
	}
	if _, err := os.Stat(filepath.Join(r.dir, identityFile)); err == nil {
		t.Error("a box id was made for a link that is off")
	}
}

func TestTheDeviceIsDescribedAsHomeAssistantWantsIt(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon.Add(-time.Minute))
	r.bridge.Apply(r.settings())
	r.up()
	box := r.box()
	d := r.discovery()
	if len(d.Device.Identifiers) != 1 || d.Device.Identifiers[0] != box || d.Device.Name != "LiferCam" ||
		d.Origin.Name == "" || d.Availability != "lifercam/"+box+"/status" || d.Device.URL != "http://192.168.1.20:8090" {
		t.Errorf("%+v", d)
	}
	ids := map[string]bool{}
	for key, c := range d.Components {
		uid, _ := c["unique_id"].(string)
		if c["platform"] == nil || uid == "" || ids[uid] || c["name"] == nil {
			t.Errorf("%s: %v", key, c)
		}
		ids[uid] = true
	}
	want := []string{"bird_heard", "bird_visit", "camera_" + safeKey("Back yard"), "last_bird", "last_heard", "last_picture",
		"species_card", "species_heard_today", "species_list", "species_today", "visits_today"}
	slices.Sort(want)
	if got := sortedKeys(d.Components); !reflect.DeepEqual(got, want) {
		t.Errorf("components %v, want %v", got, want)
	}
	for key, platform := range map[string]string{"last_picture": "image", "bird_visit": "event", "camera_" + safeKey("Back yard"): "binary_sensor", "species_card": "sensor"} {
		if d.Components[key]["platform"] != platform {
			t.Errorf("%s is a %v", key, d.Components[key]["platform"])
		}
	}
	// The same ids after a restart.
	r.bridge.Close()
	r.start()
	r.bridge.Apply(r.settings())
	eventually(t, "connected again", func() bool { return r.bridge.Status().Connected })
	if again := r.discovery(); !reflect.DeepEqual(again.Components, d.Components) || r.box() != box {
		t.Errorf("after a restart: %v", again.Components)
	}

	last := r.kept("last_bird")
	for k, v := range map[string]any{"common_name": "Northern Cardinal", "species_id": "card", "scientific_name": "Sci Northern Cardinal",
		"camera": "Back yard", "when": "2026-12-23T11:59:00Z", "seconds": 9.0, "on_list": true} {
		if last[k] != v {
			t.Errorf("last bird %s is %v, want %v", k, last[k], v)
		}
	}
	if u, _ := last["visit_url"].(string); !strings.HasPrefix(u, "http://192.168.1.20:8090/visit?") {
		t.Errorf("visit_url %q", u)
	}
	if u, _ := last["picture_url"].(string); !strings.HasPrefix(u, "http://192.168.1.20:8090/media/") {
		t.Errorf("picture_url %q", u)
	}
	if p, _ := r.broker.Retained("lifercam/" + box + "/last_picture"); !strings.HasPrefix(p, "\xff\xd8") {
		t.Error("the picture is not a JPEG")
	}
	for k, v := range map[string]any{"visits_today": 1.0, "species_today": 1.0, "species_list": 1.0} {
		if got := r.kept("totals")[k]; got != v {
			t.Errorf("%s is %v", k, got)
		}
	}
	sp := r.kept("species_card")
	for k, v := range map[string]any{"visits_today": 1.0, "common_name": "Northern Cardinal", "visits_7d": 1.0, "visits_30d": 1.0,
		"days_30d": 1.0, "regularity": "", "first_seen": "2026-12-23T11:59:00Z", "last_seen": "2026-12-23T11:59:09Z"} {
		if sp[k] != v {
			t.Errorf("species %s is %v, want %v", k, sp[k], v)
		}
	}
	if p, _ := r.broker.Retained("lifercam/" + box + "/camera_" + safeKey("Back yard")); p != "ON" {
		t.Errorf("camera %q", p)
	}
}

func TestWithNoPageAddressThereAreNoLinks(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon)
	cfg := r.settings()
	cfg.PageURL = ""
	r.bridge.Apply(cfg)
	r.up()
	last := r.kept("last_bird")
	if _, ok := last["visit_url"]; ok || last["picture_url"] != nil {
		t.Errorf("%v", last)
	}
	if r.discovery().Device.URL != "" {
		t.Error("a configuration address was made up")
	}
}

func TestOnlyWhatChangedIsSentAgain(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon)
	r.bridge.Apply(r.settings())
	r.up()
	before := len(r.broker.Log())
	time.Sleep(300 * time.Millisecond) // several timed refreshes
	if extra := r.broker.Log()[before:]; len(extra) != 0 {
		t.Errorf("sent again with nothing changed: %v", topicsOf(extra))
	}
	r.mu.Lock()
	r.cameras[0].Watching = false
	r.mu.Unlock()
	eventually(t, "the camera off", func() bool {
		p, _ := r.broker.Retained("lifercam/" + r.box() + "/camera_" + safeKey("Back yard"))
		return p == "OFF"
	})
	time.Sleep(100 * time.Millisecond)
	if got := topicsOf(r.broker.Log()[before:]); len(got) != 1 {
		t.Errorf("one camera changed, sent %v", got)
	}
}

func topicsOf(l []mqtttest.Msg) (out []string) {
	for _, m := range l {
		out = append(out, m.Topic)
	}
	return out
}

func TestAnOwnersCorrectionReachesHomeAssistantAndASpeciesLeavesTheList(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.yes("wren")
	r.visit(r.run, "card", noon.Add(-time.Hour))
	v := r.visit(r.run, "wren", noon)
	r.bridge.Apply(r.settings())
	r.up()
	if r.kept("species_wren") == nil || r.kept("last_bird")["species_id"] != "wren" {
		t.Fatal("the wren is not there to begin with")
	}
	before := len(r.broker.Log())
	// The owner renames the wren's only visit on the page.
	if err := r.st.SetMark(r.run, v.ID, store.VerdictRenamed, "jay"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the jay", func() bool { return r.kept("species_jay") != nil && r.kept("species_wren") == nil })
	eventually(t, "last bird", func() bool { return r.kept("last_bird")["species_id"] == "jay" })
	// Taken away as Home Assistant asks: first as its platform only, then not
	// at all.
	var seen []map[string]any
	for _, m := range r.broker.Log()[before:] {
		if strings.HasSuffix(m.Topic, "/config") {
			var d described
			if err := json.Unmarshal([]byte(m.Payload), &d); err != nil || !m.Retain {
				t.Fatal(err)
			}
			seen = append(seen, d.Components["species_wren"])
		}
	}
	if len(seen) < 2 || !reflect.DeepEqual(seen[0], map[string]any{"platform": "sensor"}) || seen[1] != nil {
		t.Errorf("the wren was announced as %v", seen)
	}
}

func TestASpeciesThatLeftWhileTheBoxWasOffIsStillTakenAway(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon)
	r.bridge.Apply(r.settings())
	r.up()
	r.bridge.Close()
	if err := r.st.ClearFeeder("card"); err != nil {
		t.Fatal(err)
	}
	before := len(r.broker.Log())
	r.start()
	r.bridge.Apply(r.settings())
	eventually(t, "connected", func() bool { return r.bridge.Status().Connected })
	var said []map[string]any
	for _, m := range r.broker.Log()[before:] {
		if strings.HasSuffix(m.Topic, "/config") {
			var d described
			json.Unmarshal([]byte(m.Payload), &d)
			said = append(said, d.Components["species_card"])
		}
	}
	// Described once more, taken away, then left out: a Home Assistant that has
	// started again in between ignores the removal of what it has not heard of.
	if len(said) < 3 || said[0]["unique_id"] == nil || said[0]["state_topic"] == nil ||
		!reflect.DeepEqual(said[1], map[string]any{"platform": "sensor"}) || said[2] != nil {
		t.Errorf("the species was said as %v", said)
	}
	if r.discovery().Components["species_card"] != nil || r.kept("species_card") != nil {
		t.Error("the species is still there")
	}
}

func (r *rig) events() (out []map[string]any) {
	for _, m := range r.broker.Log() {
		if strings.HasSuffix(m.Topic, "/bird_visit") {
			if m.Retain {
				r.t.Error("an event was retained")
			}
			e := map[string]any{}
			json.Unmarshal([]byte(m.Payload), &e)
			out = append(out, e)
		}
	}
	return out
}

func TestAClosedVisitFiresItsEvent(t *testing.T) {
	r := newRig(t)
	old := store.NewRunID(noon.AddDate(0, 0, -20), "live")
	if err := r.st.BeginRun(store.Run{ID: old, Started: noon.AddDate(0, 0, -20), Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	r.yes("card")
	r.yes("wren")
	r.visit(r.run, "card", noon.Add(-time.Hour))
	r.visit(old, "wren", noon.AddDate(0, 0, -10))
	r.bridge.Apply(r.settings())
	r.up()
	for i, c := range []struct {
		species, kind string
		away          any
	}{
		{"card", "visit", nil},
		{"jay", "new_species", nil},
		{"wren", "back", 10.0},
		{"wren", "visit", nil}, // only the first visit after being away is "back"
		{"jay", "visit", nil},  // still waiting for a yes: "new species" once a day, not at each visit
	} {
		v := r.visit(r.run, c.species, noon.Add(time.Duration(i)*time.Minute))
		r.bridge.Visit(r.run, v)
		eventually(t, "event "+c.kind, func() bool { return len(r.events()) == i+1 })
		e := r.events()[i]
		// A tap opens the visit, or Check for a new species.
		path := store.VisitPath(r.run, v.ID)
		if c.kind == "new_species" {
			path = "/check"
		}
		if e["path"] != path {
			t.Errorf("%s: path %v, want %s", c.species, e["path"], path)
		}
		if e["event_type"] != c.kind || e["species_id"] != c.species || e["away_days"] != c.away || e["on_list"] != (c.species != "jay") {
			t.Errorf("%s: %v", c.species, e)
		}
	}
	// An unnamed bird fires nothing.
	r.bridge.Visit(r.run, r.visit(r.run, "", noon.Add(time.Hour)))
	time.Sleep(100 * time.Millisecond)
	if n := len(r.events()); n != 5 {
		t.Errorf("%d events", n)
	}
	if r.kept("last_bird")["species_id"] != "jay" {
		t.Errorf("last bird %v", r.kept("last_bird"))
	}
}

func TestEverythingIsSaidAgainWhenHomeAssistantComesBack(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon)
	r.bridge.Apply(r.settings())
	r.up()
	before := len(r.broker.Log())
	r.broker.Send("homeassistant/status", "online")
	eventually(t, "said again", func() bool {
		got := strings.Join(topicsOf(r.broker.Log()[before:]), " ")
		for _, k := range []string{"/config", "/last_bird", "/last_picture", "/totals", "/species_card", "/status"} {
			if !strings.Contains(got, k) {
				return false
			}
		}
		return true
	})
}

func TestItConnectsAgainAfterTheBrokerDropsAndSaysWhyItCannot(t *testing.T) {
	r := newRig(t)
	r.broker.Refuse(4)
	r.bridge.Apply(r.settings())
	eventually(t, "the problem", func() bool { return r.bridge.Status().Problem == "the broker refused the user name or password" })
	// A visit while there is no broker is not waited for.
	start := time.Now()
	for range 1000 {
		r.bridge.Visit(r.run, core.Visit{ID: "x"})
	}
	if time.Since(start) > time.Second {
		t.Error("handing over a visit waited")
	}
	r.bridge.mu.Lock()
	held := len(r.bridge.queue)
	r.bridge.mu.Unlock()
	if held > queueMax {
		t.Errorf("%d visits are piled up", held)
	}
	r.broker.Refuse(0)
	r.up()
	eventually(t, "connected", func() bool { s := r.bridge.Status(); return s.Connected && s.Problem == "" })
	n := len(r.broker.Connects())
	r.broker.Drop()
	eventually(t, "connected again", func() bool { return len(r.broker.Connects()) > n && r.bridge.Status().Connected })
}

func TestClosingSaysTheBoxIsGone(t *testing.T) {
	r := newRig(t)
	r.bridge.Apply(r.settings())
	r.up()
	r.bridge.Close()
	if p, _ := r.broker.Retained("lifercam/" + r.box() + "/status"); p != "offline" {
		t.Errorf("status %q", p)
	}
}

func TestThePasswordGoesToTheBrokerAndNowhereElse(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon)
	r.broker.Refuse(5)
	r.bridge.Apply(r.settings())
	eventually(t, "refused", func() bool { return r.bridge.Status().Problem != "" })
	problem := r.bridge.Status().Problem
	r.broker.Refuse(0)
	r.up()
	r.broker.Drop()
	eventually(t, "dropped and back", func() bool { return len(r.broker.Connects()) >= 3 })
	if got := r.broker.Connects()[0].Password; got != password {
		t.Fatalf("signed in with %q", got)
	}
	everything := r.log.String() + problem + r.bridge.Status().Problem
	for _, m := range r.broker.Log() {
		everything += m.Topic + m.Payload
	}
	file, err := os.ReadFile(filepath.Join(r.dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(everything+string(file), password) {
		t.Error("the password turned up outside the sign-in")
	}
}

func TestADamagedIdentityFileIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, identityFile)
	os.WriteFile(p, []byte("{nonsense"), 0o600)
	if _, err := loadIdentity(dir); err == nil {
		t.Error("it was taken")
	}
	if raw, _ := os.ReadFile(p); string(raw) != "{nonsense" {
		t.Error("the file was written over")
	}
}

func TestTheFiguresAreThoseOfTheSpeciesPage(t *testing.T) {
	r := newRig(t)
	replay := store.NewRunID(noon, "replay")
	if err := r.st.BeginRun(store.Run{ID: replay, Started: noon, Mode: "replay", Source: "x.mkv"}); err != nil {
		t.Fatal(err)
	}
	r.yes("card")
	for d := range 45 {
		r.visit(r.run, "card", noon.AddDate(0, 0, -d))
		r.visit(r.run, "wren", noon.AddDate(0, 0, -d)) // no answer yet: not counted
	}
	v := r.visit(r.run, "jay", noon.Add(-time.Minute))
	r.st.SetMark(r.run, v.ID, store.VerdictRight, "")
	r.visit(replay, "card", noon)
	f, err := stats.LoadFeeder(r.st, noon, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if got := sortedKeys(f.Species); !reflect.DeepEqual(got, []string{"card", "jay"}) {
		t.Fatalf("species %v", got)
	}
	for id, got := range f.Species {
		want, err := stats.Load(r.st, id, noon, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", id, got, want)
		}
	}
	if f.Species["card"].Visits != 45 || f.Species["card"].Regularity != stats.Daily {
		t.Errorf("%+v", f.Species["card"])
	}
}
