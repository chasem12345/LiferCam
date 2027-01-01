package web

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/config"
)

// fakeDesk is a source that hums at 50 Hz for as long as somebody listens.
type fakeDesk struct {
	mu      sync.Mutex
	sources []SoundSource
	open    int
	heard   []HeardNow
}

func newDesk() *fakeDesk {
	return &fakeDesk{sources: []SoundSource{
		{Name: "feeder", State: "listening"},
		{Name: "back yard", State: "switched off", Mic: true, Filter: config.SoundFilter{HighpassHz: 250}},
	}}
}

func (d *fakeDesk) SoundSources() []SoundSource {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]SoundSource(nil), d.sources...)
}

func (d *fakeDesk) SoundWatch(ctx context.Context, name string) (io.ReadCloser, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open >= 2 {
		return nil, ErrManyListeners
	}
	d.open++
	return &fakeHum{d: d, ctx: ctx}, nil
}

func (d *fakeDesk) opened() int { d.mu.Lock(); defer d.mu.Unlock(); return d.open }

func (d *fakeDesk) SoundHeard(string) []HeardNow { return d.heard }

func (d *fakeDesk) SetSoundFilter(name string, f config.SoundFilter) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.sources {
		if d.sources[i].Name == name {
			d.sources[i].Filter = f
		}
	}
	return nil
}

type fakeHum struct {
	d    *fakeDesk
	ctx  context.Context
	at   int
	once sync.Once
}

func (h *fakeHum) Read(p []byte) (int, error) {
	select {
	case <-h.ctx.Done():
		return 0, io.EOF
	case <-time.After(time.Millisecond):
	}
	n := len(p) &^ 1
	for i := 0; i < n; i += 2 {
		binary.LittleEndian.PutUint16(p[i:], uint16(int16(20000*math.Sin(2*math.Pi*50*float64(h.at)/32000))))
		h.at++
	}
	return n, nil
}

func (h *fakeHum) Close() error {
	h.once.Do(func() { h.d.mu.Lock(); h.d.open--; h.d.mu.Unlock() })
	return nil
}

func deskServer(t *testing.T) (*fakeDesk, *Server, *fixture, *httptest.Server) {
	t.Helper()
	f := newFixture(t)
	d := newDesk()
	s := &Server{Store: f.st, Names: names, Loc: f.loc, Sound: d, Setup: crawlSetup{}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return d, s, f, srv
}

// stream opens a live stream and returns its first n bytes; the caller closes.
func stream(t *testing.T, srv *httptest.Server, query string, n int) ([]byte, *http.Response) {
	t.Helper()
	resp, err := http.Get(srv.URL + "/sound/live?" + query)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		return nil, resp
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(resp.Body, b); err != nil {
		t.Fatal(err)
	}
	return b, resp
}

// peakOf is the loudest of every stride-th sample from first, past the start.
func peakOf(b []byte, first, stride int) int {
	peak := 0
	for i := len(b)/4*2 + 2*first; i+1 < len(b); i += 2 * stride {
		v := int(int16(binary.LittleEndian.Uint16(b[i:])))
		peak = max(peak, v, -v)
	}
	return peak
}

func TestTheLiveSoundComesRawFilteredOrBoth(t *testing.T) {
	d, _, _, srv := deskServer(t)
	for _, c := range []struct {
		query     string
		low, high int
	}{
		{"source=feeder&view=raw&highpass=800", 19000, 20001},
		{"source=feeder&view=filtered", 19000, 20001}, // nothing saved: as it came
		{"source=feeder&view=filtered&highpass=800", 0, 100},
		{"source=back+yard&view=filtered", 0, 1000}, // its saved filter
		{"source=back+yard&view=filtered&highpass=0", 19000, 20001},
	} {
		eventually(t, func() bool { return d.opened() == 0 }) // the one before has gone
		b, resp := stream(t, srv, c.query, 64000)
		resp.Body.Close()
		if p := peakOf(b, 0, 1); p < c.low || p > c.high {
			t.Errorf("%s: peak %d", c.query, p)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Error("kept by the browser")
		}
	}
	eventually(t, func() bool { return d.opened() == 0 })
	b, resp := stream(t, srv, "source=feeder&view=both&highpass=800", 128000)
	resp.Body.Close()
	if raw, filtered := peakOf(b, 0, 2), peakOf(b, 1, 2); raw < 19000 || filtered > 100 {
		t.Errorf("side by side: %d and %d", raw, filtered)
	}
	eventually(t, func() bool { return d.opened() == 0 })
	for query, code := range map[string]int{
		"source=feeder&view=loud": 400, "source=feeder&view=raw&denoise=9": 400, "source=feeder&view=raw&highpass=x": 400,
		"source=nobody&view=raw": 404, "view=raw": 404,
	} {
		_, resp := stream(t, srv, query, 2)
		resp.Body.Close()
		if resp.StatusCode != code {
			t.Errorf("%s: %d", query, resp.StatusCode)
		}
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never came to be")
		}
	}
}

func TestTheLiveSoundIsForTwoAndForThisPageOnly(t *testing.T) {
	d, _, _, srv := deskServer(t)
	_, a := stream(t, srv, "source=feeder&view=raw", 100)
	_, b := stream(t, srv, "source=feeder&view=raw", 100)
	_, c := stream(t, srv, "source=feeder&view=raw", 100)
	if c.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("a third: %d", c.StatusCode)
	}
	c.Body.Close()
	a.Body.Close()
	b.Body.Close()
	eventually(t, func() bool { return d.opened() == 0 })
	for _, h := range []map[string]string{{"Origin": "http://evil.example"}, {"Sec-Fetch-Site": "cross-site"}, {"Host": "evil.example"}} {
		req, _ := http.NewRequest("GET", srv.URL+"/sound/live?source=feeder&view=raw", nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		req.Host = h["Host"]
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("%v: %d", h, resp.StatusCode)
		}
	}
	if d.opened() != 0 {
		t.Fatal("a refused request opened the source")
	}
	code, _, _ := post(t, srv, "/sound/save", url.Values{"source": {"feeder"}, "highpass": {"300"}}, map[string]string{"Origin": "http://evil.example"})
	if code != http.StatusForbidden || !d.SoundSources()[0].Filter.Off() {
		t.Fatalf("another site saved: %d", code)
	}
}

func TestTheSoundPageShowsTheSourceAndSavesItsFilter(t *testing.T) {
	d, _, _, srv := deskServer(t)
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, `href="/sound">Listen and tune</a>`)
	_, body = get(t, srv, "/sound")
	want(t, "sound page", body, `data-source="feeder"`, `data-live="/sound/live"`, "back yard (microphone): switched off",
		`id="start"`, "As the model hears it", "Save for this source", "measured to lose birds", `<option value="0" selected>Off</option>`)
	_, body = get(t, srv, "/sound?source=back+yard")
	want(t, "a value written by hand", body, `<option value="250" selected>250 Hz</option>`)
	if code, _ := get(t, srv, "/sound?source=nobody"); code != 404 {
		t.Error(code)
	}
	code, to, _ := post(t, srv, "/sound/save", url.Values{"source": {"back yard"}, "highpass": {"300"}, "lowpass": {"0"}, "denoise": {"2"}}, nil)
	if code != 303 || to != "/sound?saved=1&source=back+yard" {
		t.Fatal(code, to)
	}
	if f := d.SoundSources()[1].Filter; f != (config.SoundFilter{HighpassHz: 300, Denoise: 2}) {
		t.Fatalf("%+v", f)
	}
	_, body = get(t, srv, to)
	want(t, "saved", body, "Saved. The model uses it", `<option value="2" selected>Medium</option>`)
	for _, bad := range []url.Values{{"source": {"feeder"}, "denoise": {"7"}}, {"source": {"nobody"}}, {}} {
		if code, _, _ := post(t, srv, "/sound/save", bad, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	// Heard birds, without one ruled out here.
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	d.heard = []HeardNow{{Species: "jay", Start: at, End: at.Add(5 * time.Second), P: 0.8}}
	_, body = get(t, srv, "/sound/state?source=feeder")
	want(t, "state", body, `"state":"listening"`, `"name":"Blue Jay"`, `"sure":"80%"`)
}

func TestTheSoundPageStaysUnderThePrefixAndWithoutAnythingToHearSaysSo(t *testing.T) {
	_, s, f, _ := deskServer(t)
	front := behindIngress(t, s, ingress)
	_, body := get(t, front, ingress+"/sound")
	want(t, "prefixed", body, `data-live="`+ingress+`/sound/live"`, `data-state="`+ingress+`/sound/state"`,
		`action="`+ingress+`/sound/save"`, `action="`+ingress+`/sound"`, `href="`+ingress+`/settings"`)
	for _, m := range scriptPart.FindAllStringSubmatch(body, -1) {
		if a := ownAddress.FindString(withoutPrefix(m[1], ingress)); a != "" {
			t.Error("the script writes an address of its own:", a)
		}
	}
	code, to, _ := post(t, front, ingress+"/sound/save", url.Values{"source": {"feeder"}}, map[string]string{"Origin": front.URL})
	if code != 303 || !strings.HasPrefix(to, ingress+"/sound?") {
		t.Fatal(code, to)
	}
	bare := httptest.NewServer((&Server{Store: f.st, Names: names}).Handler())
	t.Cleanup(bare.Close)
	_, body = get(t, bare, "/sound")
	want(t, "nothing to hear", body, "not listening to any camera or microphone")
	if strings.Contains(body, `id="start"`) {
		t.Error("a Start button with nothing to start")
	}
}
