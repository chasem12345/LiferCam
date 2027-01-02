package homeassistant

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

// hear saves a run of sound and hands it over, as the live program does.
func (r *rig) hear(run, camera, species string, at time.Time) {
	r.t.Helper()
	h := store.Heard{Camera: camera, Species: species, Start: at, End: at.Add(10 * time.Second), P: 0.87654, Windows: 3}
	if err := r.st.SaveHeard(run, []store.Heard{h}); err != nil {
		r.t.Fatal(err)
	}
	r.bridge.Heard(run, h)
}

func (r *rig) said(key string) (out []map[string]any) {
	for _, m := range r.broker.Log() {
		if m.Topic == "lifercam/"+r.box()+"/"+key {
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

func (r *rig) saidN(key string, n int) map[string]any {
	r.t.Helper()
	eventually(r.t, key, func() bool { return len(r.said(key)) >= n })
	time.Sleep(50 * time.Millisecond)
	got := r.said(key)
	if len(got) != n {
		r.t.Fatalf("%d of %s, want %d: %v", len(got), key, n, got)
	}
	return got[n-1]
}

func TestTheHeardEntitiesAreDescribed(t *testing.T) {
	r := newRig(t)
	r.bridge.Apply(r.settings())
	r.up()
	box, d := r.box(), r.discovery()
	for key, want := range map[string]map[string]any{
		"bird_heard":          {"platform": "event", "name": "Bird heard", "state_topic": "lifercam/" + box + "/bird_heard", "event_types": []any{"heard", "first_heard", "heard_back", "new_species"}},
		"last_heard":          {"platform": "sensor", "name": "Last heard", "state_topic": "lifercam/" + box + "/last_heard", "json_attributes_topic": "lifercam/" + box + "/last_heard"},
		"species_heard_today": {"platform": "sensor", "name": "Species heard today", "state_topic": "lifercam/" + box + "/totals"},
		"bird_visit":          {"platform": "event", "event_types": []any{"visit", "new_species", "back", "test"}},
	} {
		c := d.Components[key]
		if c["unique_id"] != box+"_"+key {
			t.Errorf("%s: unique id %v", key, c["unique_id"])
		}
		for k, v := range want {
			if !reflect.DeepEqual(c[k], v) {
				t.Errorf("%s: %s is %v, want %v", key, k, c[k], v)
			}
		}
	}
	if got := r.kept("last_heard"); got == nil || got["common_name"] != nil {
		t.Errorf("last heard with nothing heard: %v", got)
	}
	if got := r.kept("totals")["species_heard_today"]; got != 0.0 {
		t.Errorf("heard today: %v", got)
	}
}

func TestABirdHeardFiresOnceInTheQuietTime(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon.Add(-time.Hour))
	r.bridge.Apply(r.settings())
	r.up()

	r.hear(r.run, "Back yard", "wren", noon)
	e := r.saidN("bird_heard", 1)
	// The wren is heard first and waits for a yes, as a species first seen does.
	for k, v := range map[string]any{"event_type": "new_species", "species_id": "wren", "common_name": "Carolina Wren",
		"scientific_name": "Sci Carolina Wren", "camera": "Back yard", "when": "2026-12-23T12:00:00Z", "sure": 0.877, "on_list": false, "path": "/check"} {
		if e[k] != v {
			t.Errorf("%s is %v, want %v", k, e[k], v)
		}
	}
	if got := r.kept("last_heard"); got["common_name"] != "Carolina Wren" || got["sure"] != 0.877 || got["event_type"] != nil || got["path"] != "/heard" {
		t.Errorf("last heard %v", got)
	}
	// It sings on: nothing more for ten minutes, but Last heard follows.
	r.wait(9 * time.Minute)
	r.hear(r.run, "Back yard", "wren", noon.Add(9*time.Minute))
	eventually(t, "last heard moves on", func() bool { return r.kept("last_heard")["when"] == "2026-12-23T12:09:00Z" })
	r.saidN("bird_heard", 1)
	// Another species, and another camera, have their own quiet time; a new
	// species is said once a day.
	r.hear(r.run, "Back yard", "card", noon.Add(9*time.Minute))
	if e = r.saidN("bird_heard", 2); e["on_list"] != true || e["event_type"] != "first_heard" {
		t.Errorf("%v", e)
	}
	r.hear(r.run, "Front", "wren", noon.Add(9*time.Minute+time.Second))
	if e = r.saidN("bird_heard", 3); e["event_type"] != "heard" {
		t.Errorf("%v", e)
	}
	r.wait(2 * time.Minute)
	r.hear(r.run, "Back yard", "wren", noon.Add(11*time.Minute))
	e = r.saidN("bird_heard", 4)
	if e["event_type"] != "heard" {
		t.Errorf("%v", e)
	}
	// What came before today of this species, for the blueprint's quiet time.
	want := []any{[]any{660.0, "new_species", "Back yard"}, []any{120.0, "heard", "Front"}}
	if !reflect.DeepEqual(e["earlier"], want) {
		t.Errorf("earlier %v", e["earlier"])
	}
	if len(r.events()) != 0 {
		t.Error("a heard bird fired the visit event")
	}
	if _, has := r.discovery().Components["species_wren"]; has {
		t.Error("a heard bird joined the list")
	}
}

func TestABirdHeardAgainAfterAWhileSaysSo(t *testing.T) {
	r := newRig(t)
	r.yes("wren")
	old := store.NewRunID(noon.AddDate(0, 0, -20), "live")
	if err := r.st.BeginRun(store.Run{ID: old, Started: noon.AddDate(0, 0, -20), Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SaveHeard(old, []store.Heard{{Camera: "Back yard", Species: "wren", Start: noon.AddDate(0, 0, -10), End: noon.AddDate(0, 0, -10)}}); err != nil {
		t.Fatal(err)
	}
	r.bridge.Apply(r.settings())
	r.up()
	r.hear(r.run, "Back yard", "wren", noon)
	if e := r.saidN("bird_heard", 1); e["event_type"] != "heard_back" {
		t.Errorf("%v", e)
	}
}

func TestTheSensorsSayWhatWasHeard(t *testing.T) {
	r := newRig(t)
	old := store.NewRunID(noon.AddDate(0, 0, -40), "live")
	if err := r.st.BeginRun(store.Run{ID: old, Started: noon.AddDate(0, 0, -40), Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	r.yes("card")
	r.yes("jay")
	r.visit(r.run, "card", noon.Add(-time.Hour))
	r.visit(r.run, "jay", noon.Add(-time.Hour))
	save := func(species string, days int) {
		at := noon.AddDate(0, 0, -days)
		if err := r.st.SaveHeard(old, []store.Heard{{Camera: "Back yard", Species: species, Start: at, End: at.Add(5 * time.Second)}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, days := range []int{0, 6, 7, 29, 30} {
		save("card", days)
	}
	save("wren", 0)
	r.bridge.Apply(r.settings())
	r.up()
	card := r.kept("species_card")
	for k, v := range map[string]any{"heard_7d": 2.0, "heard_30d": 4.0, "heard_today": 1.0, "last_heard": "2026-12-23T12:00:05Z", "visits_7d": 1.0} {
		if card[k] != v {
			t.Errorf("card %s is %v, want %v", k, card[k], v)
		}
	}
	jay := r.kept("species_jay")
	if v, has := jay["last_heard"]; !has || v != nil || jay["heard_7d"] != 0.0 || jay["heard_today"] != 0.0 || jay["heard_30d"] != 0.0 {
		t.Errorf("never heard: %v", jay)
	}
	if got := r.kept("totals")["species_heard_today"]; got != 2.0 {
		t.Errorf("heard today: %v", got)
	}
	// Ruled out at the feeder: not said as heard either.
	if err := r.st.SetFeeder("wren", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	eventually(t, "one species today", func() bool { return r.kept("totals")["species_heard_today"] == 1.0 })
	if got := r.kept("last_heard"); got["species_id"] != "card" {
		t.Errorf("last heard %v", got)
	}
	r.hear(r.run, "Back yard", "wren", noon)
	time.Sleep(100 * time.Millisecond)
	if n := len(r.said("bird_heard")); n != 0 {
		t.Errorf("a ruled out species fired %d events", n)
	}
}

func TestAReplayRunAndALinkThatIsOffSayNothingOfSound(t *testing.T) {
	r := newRig(t)
	replay := store.NewRunID(noon, "replay")
	if err := r.st.BeginRun(store.Run{ID: replay, Started: noon, Mode: "replay", Source: "x.mkv"}); err != nil {
		t.Fatal(err)
	}
	cfg := r.settings()
	cfg.On = false
	r.bridge.Apply(cfg)
	r.hear(r.run, "Back yard", "card", noon)
	time.Sleep(100 * time.Millisecond)
	if n := len(r.broker.Connects()); n != 0 {
		t.Fatalf("%d connections while off", n)
	}
	r.bridge.Apply(r.settings())
	r.up()
	r.hear(replay, "Back yard", "wren", noon)
	r.hear("no-such-run", "Back yard", "jay", noon)
	time.Sleep(200 * time.Millisecond)
	if n := len(r.said("bird_heard")); n != 0 {
		t.Errorf("%d events", n)
	}
	for _, m := range r.broker.Log() {
		if strings.Contains(m.Payload, "Carolina Wren") {
			t.Errorf("the replay's bird reached %s", m.Topic)
		}
	}
}

func TestHandingOverSoundNeverWaits(t *testing.T) {
	r := newRig(t)
	r.broker.Refuse(4)
	r.bridge.Apply(r.settings())
	eventually(t, "the problem", func() bool { return r.bridge.Status().Problem != "" })
	start := time.Now()
	for range 1000 {
		r.bridge.Heard(r.run, store.Heard{Species: "card"})
	}
	if time.Since(start) > time.Second {
		t.Error("handing over a run waited")
	}
	r.bridge.mu.Lock()
	defer r.bridge.mu.Unlock()
	if len(r.bridge.heard) > queueMax {
		t.Errorf("%d runs are piled up", len(r.bridge.heard))
	}
}

func TestTheDaysEventsStartAgainAtMidnightAndAreBounded(t *testing.T) {
	r := newRig(t)
	b := r.bridge
	b.remember("card", past{noon.Add(-13 * time.Hour), EventVisit, "a"})
	b.remember("card", past{noon, EventVisit, "a"})
	if got := b.earlier("card", noon.Add(time.Minute)); !reflect.DeepEqual(got, [][]any{{60, "visit", "a"}}) {
		t.Errorf("%v", got)
	}
	for range 2 * earlierMax {
		b.remember("card", past{noon, EventNewSpecies, "a camera with a long name"})
	}
	got := b.earlier("card", noon.Add(11*time.Hour))
	if len(got) != earlierMax || len(marshal(got)) > 14000 {
		t.Errorf("%d entries, %d bytes", len(got), len(marshal(got)))
	}
	if got := b.earlier("card", noon.Add(12*time.Hour)); len(got) != 0 {
		t.Errorf("after midnight: %d", len(got))
	}
}

func TestASpeciesFirstHeardIsNewOnceADayUntilTheYes(t *testing.T) {
	r := newRig(t)
	r.bridge.Apply(r.settings())
	r.up()
	r.hear(r.run, "Back yard", "wren", noon)
	if e := r.saidN("bird_heard", 1); e["event_type"] != "new_species" || e["path"] != "/check" || e["on_list"] != false {
		t.Errorf("first heard, no answer: %v", e)
	}
	// Past the quiet time, the same day: heard, not new again.
	r.wait(11 * time.Minute)
	r.hear(r.run, "Back yard", "wren", noon.Add(11*time.Minute))
	if e := r.saidN("bird_heard", 2); e["event_type"] != "heard" || e["path"] != "/heard" {
		t.Errorf("heard again: %v", e)
	}
	// After the yes it is on the list.
	r.yes("wren")
	r.wait(11 * time.Minute)
	r.hear(r.run, "Back yard", "wren", noon.Add(22*time.Minute))
	if e := r.saidN("bird_heard", 3); e["event_type"] != "heard" || e["on_list"] != true {
		t.Errorf("after the yes: %v", e)
	}
	if len(r.events()) != 0 {
		t.Error("a heard bird fired the visit event")
	}
}
