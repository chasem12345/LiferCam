package setup

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"lifercam/internal/box"
	"lifercam/internal/listen"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

const usbDevice = "plughw:CARD=Device,DEV=0"

// page is the Settings pages of a rig, as a browser uses them.
type browser struct {
	t    *testing.T
	r    *rig
	srv  *httptest.Server
	logs *bytes.Buffer
}

func newPage(t *testing.T) *browser {
	t.Helper()
	r := newRig(t)
	logs := &bytes.Buffer{}
	r.s.o.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.s.o.Sound = &fakeSound{}
	r.s.o.SoundDevices = func() []web.SoundDevice { return []web.SoundDevice{{Device: usbDevice, Name: "USB PnP Sound Device"}} }
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&web.Server{Store: st, Setup: r.s}).Handler())
	t.Cleanup(srv.Close)
	return &browser{t, r, srv, logs}
}

func (p *browser) do(method, path string, form url.Values) (int, string, string) {
	p.t.Helper()
	req, _ := http.NewRequest(method, p.srv.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", p.srv.URL)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), string(body)
}

func (p *browser) get(path string) string {
	p.t.Helper()
	code, _, body := p.do("GET", path, nil)
	if code != 200 {
		p.t.Fatalf("%s: %d", path, code)
	}
	return body
}

func (p *browser) post(path string, form url.Values, to string) {
	p.t.Helper()
	code, got, body := p.do("POST", path, form)
	if code != 303 || got != to {
		p.t.Fatalf("%s: %d %q %s", path, code, got, body)
	}
}

func micForm(name, address string) url.Values {
	return url.Values{"name": {name}, "kind": {"network"}, "address": {address}, "listen": {"on"}}
}

func TestAMicIsAddedChangedAndRemovedOnThePage(t *testing.T) {
	p := newPage(t)
	r := p.r
	if body := p.get("/settings"); !strings.Contains(body, "Add a microphone") || !strings.Contains(body, "No separate microphone") {
		t.Fatal("no microphones section")
	}
	if body := p.get("/settings/mic"); !strings.Contains(body, usbDevice) || !strings.Contains(body, "Listen to this microphone") {
		t.Fatal("the add page")
	}
	f := micForm("Yard", "rtsp://10.0.0.20:8554/yard")
	f.Set("user", "listener")
	f.Set("password", secret)
	p.post("/settings/mic/save", f, "/settings?done=micadded")
	m := r.saved(t).Mics[0]
	u, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	if pw, _ := u.User.Password(); pw != secret || u.User.Username() != "listener" || u.Host != "10.0.0.20:8554" || !m.Listens() {
		t.Fatalf("saved wrongly")
	}
	if len(r.box.mics) != 1 || r.box.mics[0] != m {
		t.Error("the box was not told")
	}

	// The list holds no address; the edit page holds it without the password.
	r.box.micHealth = []box.MicHealth{{Name: "Yard", Sound: listen.Health{State: listen.Listening}}}
	list, edit := p.get("/settings"), p.get("/settings/mic?name=Yard")
	if !strings.Contains(list, "Yard: listening.") || strings.Contains(list, "10.0.0.20") {
		t.Error("the list")
	}
	if !strings.Contains(edit, `value="rtsp://10.0.0.20:8554/yard"`) || !strings.Contains(edit, "Leave empty to keep the current password") {
		t.Error("the edit page")
	}

	// Saved again as shown, with another name and not listened to: the
	// password stays.
	again := micForm("Garden", "rtsp://10.0.0.20:8554/yard")
	again.Set("original", "Yard")
	again.Set("user", "listener")
	again.Del("listen")
	p.post("/settings/mic/save", again, "/settings?done=micsaved")
	g := r.saved(t).Mics[0]
	if g.Name != "Garden" || g.URL != m.URL || g.Listens() {
		t.Errorf("changed wrongly: %q %v", g.Name, g.Listens())
	}
	list = p.get("/settings")
	if !strings.Contains(list, "Garden: not listened to") {
		t.Error("the list does not say it is off")
	}

	// Another host wants the password typed again.
	moved := micForm("Garden", "rtsp://10.9.9.9/yard")
	moved.Set("original", "Garden")
	moved.Set("user", "listener")
	code, _, refused := p.do("POST", "/settings/mic/save", moved)
	if code != 400 || !strings.Contains(refused, "type the password again") {
		t.Errorf("another host: %d", code)
	}

	// Over to the USB microphone.
	usb := url.Values{"original": {"Garden"}, "name": {"Garden"}, "kind": {"usb"}, "device": {usbDevice}, "listen": {"on"}}
	p.post("/settings/mic/save", usb, "/settings?done=micsaved")
	if got := r.saved(t).Mics[0]; got.URL != "alsa:"+usbDevice || got.Transport != "" {
		t.Errorf("usb saved as %q %q", got.URL, got.Transport)
	}
	p.post("/settings/mic/remove", url.Values{"name": {"Garden"}}, "/settings?done=micremoved")
	if len(r.saved(t).Mics) != 0 || len(r.box.mics) != 0 {
		t.Error("not removed")
	}

	raw, _ := url.Parse(m.URL)
	for what, text := range map[string]string{"the log": p.logs.String(), "the list": list, "the edit page": edit, "a refusal": refused} {
		for _, s := range []string{secret, raw.User.String()} {
			if strings.Contains(text, s) {
				t.Errorf("%s holds the password", what)
			}
		}
	}
	if strings.Contains(p.logs.String(), "10.0.0.20") {
		t.Error("the log holds the address")
	}
}

func TestAnAddressWithASecretInItIsNotShown(t *testing.T) {
	p := newPage(t)
	const address = "http://10.0.0.21/audio?token=abcdef123"
	p.post("/settings/mic/save", micForm("Yard", address), "/settings?done=micadded")
	edit := p.get("/settings/mic?name=Yard")
	if strings.Contains(edit, "abcdef123") || !strings.Contains(edit, "Leave empty to keep it") {
		t.Error("the edit page shows the token")
	}
	f := micForm("Yard", "")
	f.Set("original", "Yard")
	p.post("/settings/mic/save", f, "/settings?done=micsaved")
	if got := p.r.saved(t).Mics[0].URL; got != address {
		t.Errorf("kept %q", got)
	}
	if strings.Contains(p.logs.String(), "abcdef123") {
		t.Error("the log holds the token")
	}
}

func TestWhatTheMicFormRefuses(t *testing.T) {
	p := newPage(t)
	p.r.add(t, input())
	for what, f := range map[string]url.Values{
		"a camera's name":      micForm("feeder", "rtsp://mic"),
		"no name":              micForm(" ", "rtsp://mic"),
		"no address":           micForm("a", ""),
		"a file":               micForm("a", "file:///etc/passwd"),
		"an alsa address":      micForm("a", "alsa:default"),
		"a device not offered": {"name": {"a"}, "kind": {"usb"}, "device": {"file:FILE=/tmp/x"}},
		"no kind":              {"name": {"a"}},
	} {
		if code, _, _ := p.do("POST", "/settings/mic/save", f); code != 400 {
			t.Errorf("%s: %d", what, code)
		}
	}
	if len(p.r.saved(t).Mics) != 0 {
		t.Error("something was saved")
	}
	p.post("/settings/mic/save", micForm("Yard", "rtsp://mic"), "/settings?done=micadded")
	if code, _, _ := p.do("POST", "/settings/mic/save", micForm("yard", "rtsp://mic")); code != 400 {
		t.Error("two microphones of one name")
	}
	in := input()
	in.Name = "Yard"
	f := p.r.tested(t, in)
	if _, ok := p.r.s.Save(resubmit(f)); ok {
		t.Error("a camera took a microphone's name")
	}
}

func TestTheCameraListenSwitchIsSavedAndApplied(t *testing.T) {
	p := newPage(t)
	p.r.add(t, input())
	const box1 = `<input type="checkbox" name="listen" value="on" checked> Listen to this camera`
	if !strings.Contains(p.get("/settings/camera?name=Feeder"), box1) {
		t.Fatal("the box is not there, or not ticked")
	}
	p.post("/settings/camera/listen", url.Values{"name": {"Feeder"}}, "/settings?done=camdeaf")
	if p.r.saved(t).Cameras[0].Listens() || p.r.box.cams[0].Listens() {
		t.Error("not switched off")
	}
	if strings.Contains(p.get("/settings/camera?name=Feeder"), box1) {
		t.Error("still ticked")
	}
	// Another save of the camera keeps it off.
	f, err := p.r.s.Form("Feeder", "")
	if err != nil {
		t.Fatal(err)
	}
	in := resubmit(f)
	in.Token = p.r.s.Test(t.Context(), in)
	if _, ok := p.r.s.Save(in); !ok || p.r.saved(t).Cameras[0].Listens() {
		t.Error("saving the camera switched listening on again")
	}
	p.post("/settings/camera/listen", url.Values{"name": {"Feeder"}, "listen": {"on"}}, "/settings?done=camlisten")
	if !p.r.saved(t).Cameras[0].Listens() {
		t.Error("not switched on")
	}
}

func TestOnlyTheSoundCardsThatCanRecordAreOffered(t *testing.T) {
	node := &fstest.MapFile{}
	root := fstest.MapFS{
		"proc/asound/cards": {Data: []byte(" 0 [PCH            ]: HDA-Intel - HDA Intel PCH\n                      HDA Intel PCH at 0xf7f10000 irq 30\n 1 [Device         ]: USB-Audio - USB PnP Sound Device\n                      C-Media at usb-1\n")},
		"dev/snd/pcmC0D3p":  node,
		"dev/snd/pcmC1D0c":  node,
	}
	want := []web.SoundDevice{{Device: usbDevice, Name: "USB PnP Sound Device"}}
	if got := devicesIn(root); !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	// In a container /proc/asound is hidden: /sys says which cards there are.
	delete(root, "proc/asound/cards")
	root["sys/class/sound/card1/id"] = &fstest.MapFile{Data: []byte("Device\n")}
	if got := devicesIn(root); !slices.Equal(got, []web.SoundDevice{{Device: usbDevice, Name: "Device"}}) {
		t.Errorf("from /sys: %+v", got)
	}
	// With no sound device given to the container there is nothing to record on.
	delete(root, "dev/snd/pcmC1D0c")
	delete(root, "dev/snd/pcmC0D3p")
	if got := devicesIn(root); got != nil {
		t.Errorf("no devices: %+v", got)
	}
	if got := devicesIn(os.DirFS(t.TempDir())); got != nil {
		t.Errorf("an empty machine: %+v", got)
	}
}
