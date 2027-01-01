package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/homeassistant"
	"lifercam/internal/mqtt"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

type fakeHass struct {
	applied, tried []config.MQTT
	fail           error
	status         homeassistant.Status
	alerts         int
}

func (f *fakeHass) Apply(c config.MQTT)          { f.applied = append(f.applied, c) }
func (f *fakeHass) Status() homeassistant.Status { return f.status }
func (f *fakeHass) Test(_ context.Context, c config.MQTT) error {
	f.tried = append(f.tried, c)
	return f.fail
}
func (f *fakeHass) TestAlert(context.Context) error {
	f.alerts++
	return f.fail
}

const brokerSecret = "br0ker-hunter2"

func broker() web.HomeAssistantInput {
	return web.HomeAssistantInput{On: true, Host: "192.168.1.5", Port: 1883, User: "cam", Password: brokerSecret, Prefix: "homeassistant"}
}

func hassRig(t *testing.T) (*rig, *fakeHass, *bytes.Buffer) {
	r := newRig(t)
	h, log := &fakeHass{}, &bytes.Buffer{}
	r.s.o.HomeAssistant = h
	r.s.o.Log = slog.New(slog.NewTextHandler(log, nil))
	return r, h, log
}

func TestTheHomeAssistantSettingsApplyAtOnceAndKeepThePassword(t *testing.T) {
	r, h, log := hassRig(t)
	if err := r.s.SetHomeAssistant(broker()); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || c.MQTT.Password != brokerSecret || !c.MQTT.On || len(h.applied) != 1 || h.applied[0] != c.MQTT {
		t.Fatalf("%+v %v %v", c.MQTT, err, len(h.applied))
	}
	// An empty box keeps it, also when turning the link off.
	in := broker()
	in.Password, in.On = "", false
	if err := r.s.SetHomeAssistant(in); err != nil || h.applied[1].Password != brokerSecret || h.applied[1].On {
		t.Fatalf("%v %+v", err, h.applied)
	}
	// It is not sent somewhere else, or some other way, without being typed.
	for name, change := range map[string]func(*web.HomeAssistantInput){
		"host": func(i *web.HomeAssistantInput) { i.Host = "evil.example" },
		"port": func(i *web.HomeAssistantInput) { i.Port = 1884 },
		"tls":  func(i *web.HomeAssistantInput) { i.TLS = true },
		"user": func(i *web.HomeAssistantInput) { i.User = "other" },
	} {
		in := broker()
		in.Password = ""
		change(&in)
		if err := r.s.SetHomeAssistant(in); err == nil {
			t.Errorf("%s changed and the password went along", name)
		}
		if _, _, err := r.s.TestHomeAssistant(context.Background(), in); err == nil {
			t.Errorf("%s changed and the test took the password along", name)
		}
	}
	if len(h.tried) != 0 || len(h.applied) != 2 {
		t.Fatalf("something was tried or applied: %d %d", len(h.tried), len(h.applied))
	}
	in = broker()
	in.Password, in.RemovePassword = "", true
	if err := r.s.SetHomeAssistant(in); err != nil || h.applied[2].Password != "" {
		t.Fatalf("remove: %v %+v", err, h.applied[2])
	}
	if v := r.s.Overview().HomeAssistant; v.HasPassword || v.Host != "192.168.1.5" {
		t.Errorf("%+v", v)
	}
	if strings.Contains(log.String(), brokerSecret) {
		t.Error("the password is in the log")
	}
	if len(r.box.cams) != 0 || r.box.applies != 0 || r.box.refreshes != 0 {
		t.Error("the cameras were touched")
	}
}

func TestATestedPasswordIsUsedBySaveAndShownNowhere(t *testing.T) {
	r, h, log := hassRig(t)
	h.fail = mqtt.ErrBadLogin
	line, token, err := r.s.TestHomeAssistant(context.Background(), broker())
	if err != nil || token == "" || line != "The test failed: the broker refused the user name or password." {
		t.Fatalf("%q %q %v", line, token, err)
	}
	if _, err := os.Stat(r.path); err == nil {
		t.Error("a test saved something")
	}
	in := broker()
	in.Password, in.Token = "", token
	if err := r.s.SetHomeAssistant(in); err != nil || h.applied[0].Password != brokerSecret {
		t.Fatalf("%v %+v", err, h.applied)
	}
	// An old test is forgotten.
	in = broker()
	in.Host = "other.lan"
	h.fail = nil
	line, token, _ = r.s.TestHomeAssistant(context.Background(), in)
	if line != "Connected. The broker accepted this." {
		t.Errorf("%q", line)
	}
	r.now = r.now.Add(time.Hour)
	in.Password, in.Token = "", token
	if err := r.s.SetHomeAssistant(in); err == nil {
		t.Error("an hour-old test still lends its password")
	}
	overview, _ := json.Marshal(r.s.Overview())
	if strings.Contains(line+log.String()+string(overview), brokerSecret) {
		t.Error("the password turned up")
	}
}

func TestThePasswordIsOnNoPageAndNotInStatusJSON(t *testing.T) {
	r, h, _ := hassRig(t)
	if err := r.s.SetHomeAssistant(broker()); err != nil {
		t.Fatal(err)
	}
	h.status = homeassistant.Status{On: true, Problem: mqtt.ErrBadLogin.Error()}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	defer srv.Close()
	for _, path := range []string{"/settings", "/status.json", "/"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		resp.Body.Close()
		if strings.Contains(body.String(), brokerSecret) {
			t.Errorf("%s holds the password", path)
		}
	}
	// And the answer to a test of it.
	form := url.Values{"host": {"192.168.1.5"}, "port": {"1883"}, "user": {"cam"}, "password": {brokerSecret}, "prefix": {"homeassistant"}}
	req, _ := http.NewRequest("POST", srv.URL+"/settings/homeassistant/test", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", srv.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	body.ReadFrom(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.Contains(body.String(), brokerSecret) {
		t.Errorf("test answer: %d", resp.StatusCode)
	}
}

func TestTheTestAlertGoesToTheRunningLink(t *testing.T) {
	r, h, _ := hassRig(t)
	if err := r.s.TestAlert(context.Background()); err != nil || h.alerts != 1 {
		t.Fatalf("%v %d", err, h.alerts)
	}
	h.fail = errors.New("no.")
	if err := r.s.TestAlert(context.Background()); err != h.fail {
		t.Errorf("%v", err)
	}
	r.s.o.HomeAssistant = nil
	if err := r.s.TestAlert(context.Background()); err == nil {
		t.Error("a box with no link took it")
	}
}

func TestTheProxysAddressIsSavedAndCountsAtOnce(t *testing.T) {
	r, _, _ := hassRig(t)
	save := func(address *string) error {
		in := broker()
		in.ProxyFrom = address
		return r.s.SetHomeAssistant(in)
	}
	typed := func(s string) *string { return &s }
	inFile := func() string {
		c, err := config.Load(r.s.o.Path, false)
		if err != nil {
			t.Fatal(err)
		}
		return c.ProxyFrom
	}
	if err := save(typed("::ffff:192.168.1.7")); err != nil {
		t.Fatal(err)
	}
	if got := r.s.ProxyFrom().String(); got != "192.168.1.7" || inFile() != "192.168.1.7" {
		t.Fatalf("in force %s, in the file %q", got, inFile())
	}
	// A form with no such box, and an address that is not one, change nothing.
	if err := save(nil); err != nil || inFile() != "192.168.1.7" {
		t.Errorf("no box: %v %q", err, inFile())
	}
	for _, bad := range []string{"homeassistant.local", "192.168.1.7:8123", "192.168.1.0/24", "0.0.0.0", "fe80::1%eth0"} {
		if err := save(typed(bad)); err == nil || inFile() != "192.168.1.7" {
			t.Errorf("%q was taken", bad)
		}
	}
	// The flag holds in place of the setting.
	r.s.o.ProxyFromFlag = "10.0.0.2"
	if err := save(typed("10.0.0.3")); err != nil || inFile() != "192.168.1.7" || r.s.ProxyFrom().String() != "10.0.0.2" {
		t.Errorf("with the flag: %v, file %q, in force %s", err, inFile(), r.s.ProxyFrom())
	}
	r.s.o.ProxyFromFlag = ""
	if err := save(typed("")); err != nil || inFile() != "" || r.s.ProxyFrom().IsValid() {
		t.Errorf("cleared: %v %q", err, inFile())
	}
}
