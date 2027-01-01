package homeassistant

import (
	"bytes"
	"context"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

func (r *rig) pictures() (out []string, retained []bool) {
	for _, m := range r.broker.Log() {
		if m.Topic == "lifercam/"+r.box()+"/last_picture" {
			out, retained = append(out, m.Payload), append(retained, m.Retain)
		}
	}
	return out, retained
}

func TestTheTestAlertIsRefusedPlainlyWithNoLink(t *testing.T) {
	r := newRig(t)
	if err := r.bridge.TestAlert(context.Background()); err != errTestOff {
		t.Errorf("off: %v", err)
	}
	r.broker.Refuse(4)
	r.bridge.Apply(r.settings())
	eventually(t, "the problem", func() bool { return r.bridge.Status().Problem != "" })
	if err := r.bridge.TestAlert(context.Background()); err != errTestDown {
		t.Errorf("not connected: %v", err)
	}
}

func TestTheTestAlertIsOneMarkedEvent(t *testing.T) {
	r := newRig(t)
	r.yes("card")
	r.visit(r.run, "card", noon.Add(-time.Minute))
	r.bridge.Apply(r.settings())
	r.up()
	eventually(t, "connected", func() bool { return r.bridge.Status().Connected })
	last, _ := r.broker.Retained("lifercam/" + r.box() + "/last_bird")
	sent, _ := r.pictures()
	if err := r.bridge.TestAlert(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := r.saidN("bird_visit", 1)
	for k, v := range map[string]any{"event_type": "test", "species_id": "test", "common_name": "Test bird", "camera": "test",
		"when": "2026-12-23T12:00:00Z", "on_list": false, "path": "/"} {
		if e[k] != v {
			t.Errorf("%s is %v, want %v", k, e[k], v)
		}
	}
	if u, _ := e["picture_url"].(string); !strings.HasPrefix(u, "http://192.168.1.20:8090/media/") {
		t.Errorf("picture_url %q", u)
	}
	if now, _ := r.broker.Retained("lifercam/" + r.box() + "/last_bird"); now != last {
		t.Errorf("Last bird changed: %s", now)
	}
	// The newest bird's picture is there already.
	if after, _ := r.pictures(); len(after) != len(sent) {
		t.Error("a picture was sent though there is a bird's")
	}
}

func TestWithNoBirdYetTheTestAlertBringsADrawnPicture(t *testing.T) {
	r := newRig(t)
	r.bridge.Apply(r.settings())
	r.up()
	eventually(t, "connected", func() bool { return r.bridge.Status().Connected })
	if err := r.bridge.TestAlert(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := r.saidN("bird_visit", 1); e["picture_url"] != nil {
		t.Errorf("%v", e)
	}
	got, retained := r.pictures()
	if len(got) != 1 || retained[0] {
		t.Fatalf("%d pictures, retained %v", len(got), retained)
	}
	img, err := jpeg.Decode(bytes.NewReader([]byte(got[0])))
	if err != nil || img.Bounds().Dx() != 320 {
		t.Error("not the drawn picture", err)
	}
}
