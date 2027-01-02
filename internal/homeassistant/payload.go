package homeassistant

// What Home Assistant is told: the discovery message and the states. The
// layout follows https://www.home-assistant.io/integrations/mqtt/ (device
// discovery) and the pages of the sensor, binary_sensor, event and image
// platforms.

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// The kinds of Bird visit event.
const (
	EventVisit      = "visit"
	EventNewSpecies = "new_species" // a species not yet on the feeder list, seen (this event) or heard (Bird heard)
	EventBack       = "back"        // back after stats.BackAfterDays or more
)

// The component keys that are always there.
const (
	keyLast         = "last_bird"
	keyPicture      = "last_picture"
	keyEvent        = "bird_visit"
	keyVisitsToday  = "visits_today"
	keySpeciesToday = "species_today"
	keySpeciesList  = "species_list"

	speciesPrefix = "species_"
	cameraPrefix  = "camera_"
)

// component is one entity in the discovery message.
type component map[string]any

// topics are the box's topics.
type topics struct{ box, prefix string }

func (t topics) base() string         { return "lifercam/" + t.box }
func (t topics) availability() string { return t.base() + "/status" }
func (t topics) of(key string) string { return t.base() + "/" + key }
func (t topics) totals() string       { return t.base() + "/totals" }
func (t topics) discovery() string    { return t.prefix + "/device/" + t.box + "/config" }
func (t topics) birth() string        { return t.prefix + "/status" }

// safeKey makes a species id or a camera name fit for a key and a topic. Two
// different names never give the same one.
func safeKey(name string) string { return store.FolderName(name) }

// camera is one camera as Home Assistant is told of it.
type Camera struct {
	Name     string
	Watching bool
}

// components lists every entity there is now.
func components(t topics, species []string, names Names, cameras []Camera) map[string]component {
	out := map[string]component{}
	add := func(key, platform, name string, c component) {
		c["platform"], c["name"], c["unique_id"] = platform, name, t.box+"_"+key
		out[key] = c
	}
	add(keyLast, "sensor", "Last bird", component{
		"state_topic": t.of(keyLast), "value_template": "{{ value_json.common_name }}",
		"json_attributes_topic": t.of(keyLast), "icon": "mdi:bird"})
	add(keyPicture, "image", "Last bird picture", component{
		"image_topic": t.of(keyPicture), "content_type": "image/jpeg"})
	add(keyEvent, "event", "Bird visit", component{
		"state_topic": t.of(keyEvent), "event_types": []string{EventVisit, EventNewSpecies, EventBack, EventTest}, "icon": "mdi:bird"})
	add(keyHeard, "event", "Bird heard", component{
		"state_topic": t.of(keyHeard), "event_types": []string{EventHeard, EventFirstHeard, EventHeardBack, EventNewSpecies}, "icon": "mdi:ear-hearing"})
	add(keyLastHeard, "sensor", "Last heard", component{
		"state_topic": t.of(keyLastHeard), "value_template": "{{ value_json.common_name }}",
		"json_attributes_topic": t.of(keyLastHeard), "icon": "mdi:ear-hearing"})
	number := func(key, name, topic, field string) component {
		add(key, "sensor", name, component{
			"state_topic": topic, "value_template": "{{ value_json." + field + " }}",
			"state_class": "measurement", "icon": "mdi:bird"})
		return out[key]
	}
	number(keyVisitsToday, "Visits today", t.totals(), keyVisitsToday)
	number(keySpeciesToday, "Species today", t.totals(), keySpeciesToday)
	number(keySpeciesList, "Species on the list", t.totals(), keySpeciesList)
	number(keyHeardToday, "Species heard today", t.totals(), keyHeardToday)
	for _, id := range species {
		key := speciesPrefix + safeKey(id)
		name := names.Common(id)
		if name == "" {
			name = id
		}
		number(key, name, t.of(key), keyVisitsToday)["json_attributes_topic"] = t.of(key)
	}
	for _, c := range cameras {
		key := cameraPrefix + safeKey(c.Name)
		add(key, "binary_sensor", c.Name+" camera", component{
			"state_topic": t.of(key), "device_class": "connectivity", "payload_on": "ON", "payload_off": "OFF"})
	}
	return out
}

// stub is the least that describes a component which has gone, so that it can
// be taken away from a Home Assistant that has forgotten it.
func stub(t topics, key, platform string, names Names) component {
	name := key
	if id, ok := strings.CutPrefix(key, speciesPrefix); ok && names.Common(id) != "" {
		name = names.Common(id)
	}
	return component{"platform": platform, "name": name, "unique_id": t.box + "_" + key, "state_topic": t.of(key)}
}

// discovery is the one message that describes the device. A component in gone
// is given as its platform only, which takes it away.
func discovery(t topics, pageURL string, comps map[string]component, gone map[string]string) []byte {
	all := map[string]component{}
	for key, platform := range gone {
		all[key] = component{"platform": platform}
	}
	for key, c := range comps {
		all[key] = c
	}
	device := map[string]any{
		"identifiers": []string{t.box}, "name": "LiferCam", "manufacturer": "LiferCam", "model": "Bird feeder camera",
	}
	if pageURL != "" {
		device["configuration_url"] = pageURL
	}
	return marshal(map[string]any{
		"device":             device,
		"origin":             map[string]any{"name": "LiferCam"},
		"availability_topic": t.availability(),
		"components":         all,
	})
}

// marshal writes JSON with its keys sorted, so the same facts give the same
// bytes and only what changed is sent.
func marshal(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil { // only strings, numbers, maps and lists go in
		panic(err)
	}
	return raw
}

// bird is what is said of one visit: the attributes of Last bird and of the
// Bird visit event.
type bird struct {
	SpeciesID  string `json:"species_id"`
	Common     string `json:"common_name"`
	Scientific string `json:"scientific_name"`
	Camera     string `json:"camera"`
	When       string `json:"when"`
	Seconds    int    `json:"seconds"`
	OnList     bool   `json:"on_list"`
	// Path is the page of LiferCam an alert about this opens, from its root.
	Path       string `json:"path"`
	VisitURL   string `json:"visit_url,omitempty"`
	PictureURL string `json:"picture_url,omitempty"`
}

func birdOf(e store.EffVisit, names Names, pageURL string, onList bool, loc *time.Location) bird {
	b := bird{SpeciesID: e.Species, Common: names.Common(e.Species), Scientific: names.Scientific(e.Species),
		Camera: e.Camera, When: e.Start.In(loc).Format(time.RFC3339),
		Seconds: int(e.End.Sub(e.Start).Round(time.Second) / time.Second), OnList: onList, Path: store.VisitPath(e.Run, e.ID)}
	if b.Common == "" {
		b.Common = e.Species
	}
	if pageURL != "" {
		b.VisitURL = pageURL + "/visit?" + url.Values{"run": {e.Run}, "id": {e.ID}}.Encode()
		if e.BestFile != "" {
			parts := strings.Split(e.BestFile, "/")
			for i := range parts {
				parts[i] = url.PathEscape(parts[i])
			}
			b.PictureURL = pageURL + "/media/" + strings.Join(parts, "/")
		}
	}
	return b
}

// noBird is the state of Last bird when no visit has a name.
func noBird() []byte { return []byte(`{"common_name":null}`) }

// event is the Bird visit message. earlier is for the alert blueprint
// (alerts.go).
func event(kind string, awayDays int, b bird, earlier [][]any) []byte {
	m := fields(marshal(b))
	m["event_type"], m["earlier"] = kind, earlier
	// A new species waits for the owner's yes, which is given on Check.
	if kind == EventNewSpecies {
		m["path"] = "/check"
	}
	if kind == EventBack {
		m["away_days"] = awayDays
	}
	return marshal(m)
}

// totals are the numbers for the whole feeder.
func totals(f stats.Feeder, heardToday int) []byte {
	visits, species := 0, 0
	for _, fig := range f.Species {
		if n := today(fig); n > 0 {
			visits += n
			species++
		}
	}
	return marshal(map[string]int{keyVisitsToday: visits, keySpeciesToday: species, keySpeciesList: len(f.Species), keyHeardToday: heardToday})
}

func sum(counts []stats.Count) (n int) {
	for _, c := range counts {
		n += c.Visits
	}
	return n
}

func today(f stats.Figures) (n int) {
	for _, v := range f.HoursDay {
		n += v
	}
	return n
}

// speciesState is one species' sensor: its state is visits_today, the rest are
// attributes. The numbers are those of the species' page.
func speciesState(id string, f stats.Figures, names Names, loc *time.Location) []byte {
	regularity := string(f.Regularity) // the page's word, which it writes with a capital
	if regularity != "" {
		regularity = strings.ToUpper(regularity[:1]) + regularity[1:]
	}
	return marshal(map[string]any{
		keyVisitsToday: today(f), "common_name": names.Common(id), "scientific_name": names.Scientific(id),
		"first_seen": f.First.In(loc).Format(time.RFC3339), "last_seen": f.Last.In(loc).Format(time.RFC3339),
		"visits_7d": sum(f.Last7), "visits_30d": sum(f.Last30), "days_30d": f.SeenDays, "regularity": regularity,
	})
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
