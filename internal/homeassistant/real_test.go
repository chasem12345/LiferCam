package homeassistant

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/mqtt"
)

// These run against a real Mosquitto:
//
//	LIFERCAM_MQTT_BROKER=127.0.0.1:18831        the broker (turns them on)
//	LIFERCAM_MQTT_USER, LIFERCAM_MQTT_PASSWORD  when it wants a sign-in
//	LIFERCAM_MQTT_CONTAINER                     its container's name, to stop and start it
//
// See tools/hacheck/README.md.

// observer listens to everything the box says.
type observer struct {
	c    *mqtt.Client
	mu   sync.Mutex
	got  map[string][]byte
	seen map[string]int
}

func observe(t *testing.T, o mqtt.Options, filters ...string) *observer {
	t.Helper()
	o.ClientID = "observer" + randomHex()
	var c *mqtt.Client
	var err error
	eventually(t, "the broker takes the observer", func() bool {
		c, err = mqtt.Dial(context.Background(), o)
		return err == nil
	})
	ob := &observer{c: c, got: map[string][]byte{}, seen: map[string]int{}}
	go func() {
		for {
			select {
			case m := <-c.Messages():
				ob.mu.Lock()
				ob.got[m.Topic] = m.Payload
				ob.seen[m.Topic]++
				ob.mu.Unlock()
			case <-c.Done():
				return
			}
		}
	}()
	t.Cleanup(c.Disconnect)
	for _, f := range filters {
		if err := c.Subscribe(context.Background(), f, 1); err != nil {
			t.Fatal(err)
		}
	}
	return ob
}

func (o *observer) last(topic string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.got[topic])
}

func (o *observer) count(topic string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.seen[topic]
}

func TestAgainstARealBroker(t *testing.T) {
	addr := os.Getenv("LIFERCAM_MQTT_BROKER")
	if addr == "" {
		t.Skip("LIFERCAM_MQTT_BROKER is not set")
	}
	host, portText, _ := strings.Cut(addr, ":")
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal("LIFERCAM_MQTT_BROKER must be host:port")
	}
	user, pass := os.Getenv("LIFERCAM_MQTT_USER"), os.Getenv("LIFERCAM_MQTT_PASSWORD")

	r := newRig(t)
	cfg := r.settings()
	cfg.Host, cfg.Port, cfg.User, cfg.Password = host, port, user, pass
	// Each run has a prefix of its own, so nothing left on the broker counts.
	cfg.Prefix = "test" + randomHex()
	if err := Test(context.Background(), cfg); err != nil {
		t.Fatalf("the Test button: %v", err)
	}
	if user != "" {
		bad := cfg
		bad.Password = "wrong-" + randomHex()
		err := Test(context.Background(), bad)
		t.Logf("a wrong password: %v", err)
		if err != mqtt.ErrBadLogin && err != mqtt.ErrNotAllowed {
			t.Errorf("a wrong password gave %v", err)
		}
		bad.User, bad.Password = "", ""
		err = Test(context.Background(), bad)
		t.Logf("no user at all: %v", err)
		if err == nil {
			t.Error("the broker took a sign-in with no user")
		}
	}

	r.yes("card")
	v := r.visit(r.run, "card", noon.Add(-time.Minute))
	r.bridge.Apply(cfg)
	eventually(t, "connected", func() bool { return r.bridge.Status().Connected })
	box := r.box()
	base, config := "lifercam/"+box, cfg.Prefix+"/device/"+box+"/config"
	o := mqtt.Options{Address: addr, User: user, Password: pass}
	ob := observe(t, o, base+"/#", config)
	eventually(t, "the retained states", func() bool {
		return ob.last(base+"/status") == "online" && ob.last(config) != "" && strings.HasPrefix(ob.last(base+"/last_picture"), "\xff\xd8") &&
			strings.Contains(ob.last(base+"/last_bird"), "Northern Cardinal") && ob.last(base+"/species_card") != ""
	})
	r.bridge.Visit(r.run, v)
	eventually(t, "the event", func() bool { return strings.Contains(ob.last(base+"/bird_visit"), `"event_type":"visit"`) })

	// Home Assistant's birth message brings everything again.
	n := ob.count(config)
	if err := ob.c.Publish(context.Background(), mqtt.Message{Topic: cfg.Prefix + "/status", Payload: []byte("online"), QoS: 1}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "said again after the birth message", func() bool { return ob.count(config) > n })

	name := os.Getenv("LIFERCAM_MQTT_CONTAINER")
	if name == "" {
		t.Log("no LIFERCAM_MQTT_CONTAINER: the broker is not stopped")
		return
	}
	docker := func(args ...string) {
		if out, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Fatalf("docker %v: %v: %s", args, err, out)
		}
	}
	docker("stop", name)
	defer docker("start", name)
	eventually(t, "the loss is noticed", func() bool { s := r.bridge.Status(); return !s.Connected && s.Problem != "" })
	t.Logf("with the broker stopped: %s", r.bridge.Status().Problem)
	start := time.Now()
	r.bridge.Visit(r.run, v)
	if time.Since(start) > 100*time.Millisecond {
		t.Error("handing over a visit waited for the broker")
	}
	docker("start", name)
	for end := time.Now().Add(90 * time.Second); !r.bridge.Status().Connected; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never connected again")
		}
	}
	again := observe(t, o, base+"/#", config)
	eventually(t, "everything is there again", func() bool {
		return again.last(base+"/status") == "online" && again.last(config) != "" && again.last(base+"/species_card") != "" &&
			strings.HasPrefix(again.last(base+"/last_picture"), "\xff\xd8")
	})
	// Stopping the box says it is gone.
	r.bridge.Close()
	eventually(t, "offline", func() bool { return again.last(base+"/status") == "offline" })
}
