package web

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type haSetup struct {
	emptySetup
	view  *HomeAssistantView
	saved *[]HomeAssistantInput
	err   error
}

func (h haSetup) Overview() Overview { return Overview{HomeAssistant: *h.view} }
func (h haSetup) SetHomeAssistant(in HomeAssistantInput) error {
	if h.err != nil {
		return h.err
	}
	*h.saved = append(*h.saved, in)
	return nil
}
func (h haSetup) TestHomeAssistant(_ context.Context, in HomeAssistantInput) (string, string, error) {
	if h.err != nil {
		return "", "", h.err
	}
	*h.saved = append(*h.saved, in)
	return "The test failed: the broker refused the user name or password.", "tok123", nil
}

func haForm1() url.Values {
	return url.Values{"on": {"on"}, "host": {" 192.168.1.5 "}, "port": {"8883"}, "tls": {"on"}, "user": {"cam"},
		"password": {"hunter2secret"}, "prefix": {"homeassistant"}, "pageurl": {"http://192.168.1.20:8090"}}
}

func TestTheHomeAssistantSettingsAreShownSavedAndTested(t *testing.T) {
	f := newFixture(t)
	view := &HomeAssistantView{}
	var saved []HomeAssistantInput
	setup := haSetup{view: view, saved: &saved}
	srv := httptest.NewServer((&Server{Store: f.st, Setup: setup}).Handler())
	defer srv.Close()

	_, body := get(t, srv, "/settings")
	want(t, "off", body, "<h2>Home Assistant</h2>", "Off. Nothing is sent anywhere.", `name="port" value="1883"`, `value="homeassistant"`)
	if strings.Contains(body, "removepassword") {
		t.Error("offers to remove a password there is none of")
	}
	*view = HomeAssistantView{On: true, Host: "broker.lan", Port: 1883, User: "cam", HasPassword: true, Connected: true,
		Since: time.Date(2026, 12, 23, 9, 14, 0, 0, time.Local)}
	_, body = get(t, srv, "/settings")
	want(t, "connected", body, "Connected since ", "9:14 am.", `value="broker.lan"`, "Remove the password", "Leave empty to keep the current password.")
	view.Connected, view.Problem = false, "nothing answers at that address"
	_, body = get(t, srv, "/settings")
	want(t, "problem", body, "Not connected: nothing answers at that address. LiferCam keeps trying.")

	code, to, _ := post(t, srv, "/settings/homeassistant", haForm1(), nil)
	if code != 303 || to != "/settings?done=ha" || len(saved) != 1 {
		t.Fatalf("save: %d %s", code, to)
	}
	if got := saved[0]; got != (HomeAssistantInput{On: true, TLS: true, Host: "192.168.1.5", Port: 8883, User: "cam",
		Password: "hunter2secret", Prefix: "homeassistant", PageURL: "http://192.168.1.20:8090"}) {
		t.Errorf("handed on %+v", got)
	}
	form := haForm1()
	form.Del("on")
	form.Set("removepassword", "on")
	if _, to, _ = post(t, srv, "/settings/homeassistant", form, nil); to != "/settings?done=haoff" || saved[1].On || !saved[1].RemovePassword {
		t.Errorf("off: %s %+v", to, saved[1])
	}

	code, _, body = post(t, srv, "/settings/homeassistant/test", haForm1(), nil)
	if code != 200 {
		t.Fatalf("test: %d", code)
	}
	want(t, "tested", body, "The test failed: the broker refused the user name or password.", `name="token" value="tok123"`, `value="192.168.1.5"`, `value="8883"`)
	if strings.Contains(body, "hunter2secret") {
		t.Error("the password came back to the browser")
	}

	// The Home Assistant machine's address: handed on only when the form has the
	// box, and greyed out when -proxy-from holds it.
	if saved[0].ProxyFrom != nil {
		t.Errorf("a form with no proxy box handed on %q", *saved[0].ProxyFrom)
	}
	withProxy := haForm1()
	withProxy.Set("proxyfrom", " 192.168.1.7 ")
	post(t, srv, "/settings/homeassistant", withProxy, nil)
	if got := saved[len(saved)-1].ProxyFrom; got == nil || *got != "192.168.1.7" {
		t.Errorf("the proxy's address: %v", got)
	}
	_, _, body = post(t, srv, "/settings/homeassistant/test", withProxy, nil)
	want(t, "kept in the form", body, `name="proxyfrom" value="192.168.1.7"`)
	view.ProxyFrom, view.ProxyFromFixed = "192.168.1.8", true
	_, body = get(t, srv, "/settings")
	want(t, "fixed", body, `value="192.168.1.8" disabled`, "Set by -proxy-from")
	if strings.Contains(body, `name="proxyfrom"`) {
		t.Error("a fixed address can still be posted")
	}
	view.ProxyFrom, view.ProxyFromFixed = "", false

	// A post from elsewhere, a port that is not one, a refusal from the box.
	n := len(saved)
	for _, path := range []string{"/settings/homeassistant", "/settings/homeassistant/test"} {
		for _, hdr := range []map[string]string{{"Origin": "http://elsewhere.example"}, {"Accept": "*/*"}} {
			if code, _, _ = post(t, srv, path, haForm1(), hdr); code != 403 {
				t.Errorf("%s from elsewhere: %d", path, code)
			}
		}
		for _, port := range []string{"many", "0", "70000", "-1"} {
			form := haForm1()
			form.Set("port", port)
			if code, _, body = post(t, srv, path, form, nil); code != 400 || strings.Contains(body, "hunter2secret") {
				t.Errorf("%s port %s: %d", path, port, code)
			}
		}
		if code, _, _ = post(t, f.srv, path, haForm1(), nil); code != 404 {
			t.Errorf("%s on a copy with no setup: %d", path, code)
		}
	}
	if len(saved) != n {
		t.Error("something refused was taken")
	}
	setup.err = errors.New("A password needs a user name.")
	bad := httptest.NewServer((&Server{Store: f.st, Setup: setup}).Handler())
	defer bad.Close()
	for _, path := range []string{"/settings/homeassistant", "/settings/homeassistant/test"} {
		code, _, body = post(t, bad, path, haForm1(), nil)
		if code != 400 || !strings.Contains(body, "A password needs a user name.") || strings.Contains(body, "hunter2secret") {
			t.Errorf("%s refused: %d", path, code)
		}
	}
}

func (h haSetup) TestAlert(context.Context) error {
	if h.err != nil {
		return h.err
	}
	*h.saved = append(*h.saved, HomeAssistantInput{Token: "alert"})
	return nil
}

func TestTheTestAlertButtonSaysWhatItDid(t *testing.T) {
	f := newFixture(t)
	view := &HomeAssistantView{}
	var saved []HomeAssistantInput
	srv := httptest.NewServer((&Server{Store: f.st, Setup: haSetup{view: view, saved: &saved}}).Handler())
	defer srv.Close()
	const path = "/settings/homeassistant/testalert"

	_, body := get(t, srv, "/settings")
	want(t, "the button", body, `action="`+path+`"`, "Send a test alert")
	for _, hdr := range []map[string]string{{"Origin": "http://elsewhere.example"}, {"Accept": "*/*"}} {
		if code, _, _ := post(t, srv, path, url.Values{}, hdr); code != 403 {
			t.Errorf("from elsewhere: %d", code)
		}
	}
	if code, _, _ := post(t, f.srv, path, url.Values{}, nil); code != 404 {
		t.Errorf("on a copy with no setup: %d", code)
	}
	if len(saved) != 0 {
		t.Fatal("something refused was sent")
	}
	code, to, _ := post(t, srv, path, url.Values{}, nil)
	if code != 303 || to != "/settings?done=hatest" || len(saved) != 1 {
		t.Fatalf("%d %s %d", code, to, len(saved))
	}
	_, body = get(t, srv, to)
	want(t, "said", body, "Sent one test event to Home Assistant", "Test bird")

	off := httptest.NewServer((&Server{Store: f.st, Setup: haSetup{view: view, saved: &saved,
		err: errors.New("Home Assistant is turned off, so no test alert was sent.")}}).Handler())
	defer off.Close()
	code, _, body = post(t, off, path, url.Values{}, nil)
	if code != 400 || !strings.Contains(body, "Home Assistant is turned off, so no test alert was sent.") {
		t.Errorf("refusal: %d", code)
	}
}
