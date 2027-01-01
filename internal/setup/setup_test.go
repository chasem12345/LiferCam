package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/box"
	"lifercam/internal/capture"
	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/pipeline"
	"lifercam/internal/store"
	"lifercam/internal/web"
)

// secret has the characters that break an address written by hand.
const secret = "Zq7#vx@Lm/9? p%w"

// fakeProbe answers by path: a size for a stream that works, else a failure.
type fakeProbe struct {
	mu      sync.Mutex
	streams map[string][2]int // path (with query) -> width, height
	failure capture.Failure   // for every other address
	asked   []string
}

func (f *fakeProbe) Look(_ context.Context, address, _ string) (capture.Seen, error) {
	u, err := url.Parse(address)
	if err != nil {
		return capture.Seen{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, address)
	if s, ok := f.streams[u.RequestURI()]; ok {
		return capture.Seen{Info: capture.Info{Width: s[0], Height: s[1], Codec: "h264", FPS: 15}, Audio: true}, nil
	}
	return capture.Seen{}, &capture.LookError{Failure: f.failure}
}

func (f *fakeProbe) Still(context.Context, string, string) ([]byte, error) {
	return []byte("\xff\xd8picture\xff\xd9"), nil
}

func (f *fakeProbe) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

// fakeBox remembers what it was told to run.
type fakeBox struct {
	mu        sync.Mutex
	cams      []config.Camera
	applies   int
	refreshes int
	health    []box.Health
	mics      []config.Mic
	micHealth []box.MicHealth
}

func (b *fakeBox) ApplyMics(m []config.Mic) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mics = slices.Clone(m)
}
func (b *fakeBox) MicHealth() []box.MicHealth {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.micHealth)
}

func (b *fakeBox) Apply(c []config.Camera) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cams, b.applies = slices.Clone(c), b.applies+1
}
func (b *fakeBox) Refresh() { b.mu.Lock(); defer b.mu.Unlock(); b.refreshes++ }
func (b *fakeBox) Health() []box.Health {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.health)
}
func (b *fakeBox) Status() []pipeline.Status { return []pipeline.Status{{FinderMS: 58, NamerMS: 340}} }

type fakePlace struct {
	err            error
	country, state string
}

func (p *fakePlace) Prepare(country, state string) (func(), error) {
	if p.err != nil {
		return nil, p.err
	}
	return func() { p.country, p.state = country, state }, nil
}

func (p *fakePlace) Info() PlaceInfo {
	return PlaceInfo{Areas: []birdid.PlaceArea{{Country: "US"}, {Country: "US", State: "US-OK"}, {Country: "CA", State: "CA-ON"}},
		Species: 351, Month: 12, Follows: true, Credit: birdid.PlaceDataCredit}
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type rig struct {
	s     *Setup
	box   *fakeBox
	probe *fakeProbe
	place *fakePlace
	path  string
	now   time.Time
}

// newRig is a first start in an empty folder.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{box: &fakeBox{}, place: &fakePlace{}, path: filepath.Join(t.TempDir(), "lifercam.json"), now: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC),
		probe: &fakeProbe{failure: capture.FailureNoStream, streams: map[string][2]int{
			"/Preview_01_sub": {640, 360}, "/Preview_01_main": {3840, 2160}}}}
	cfg, err := config.Load(r.path, true)
	if err != nil {
		t.Fatal(err)
	}
	r.s = New(Options{Path: r.path, Config: cfg, Box: r.box, Place: r.place, Prober: r.probe, Log: quiet, Now: func() time.Time { return r.now }})
	return r
}

func input() web.CameraInput {
	return web.CameraInput{Name: "Feeder", Brand: brandReolink, Address: "192.168.1.40", User: "admin", Password: secret}
}

// tested runs a test and returns the form for it.
func (r *rig) tested(t *testing.T, in web.CameraInput) web.CameraForm {
	t.Helper()
	f, err := r.s.Form("", r.s.Test(context.Background(), in))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// resubmit is what the browser sends back from a tested form: the password box
// is empty.
func resubmit(f web.CameraForm) web.CameraInput {
	return web.CameraInput{Original: f.Original, Token: f.Token, Name: f.Name, Brand: f.Brand, Address: f.Address,
		User: f.User, SmallURL: f.SmallURL, LargeURL: f.LargeURL}
}

func (r *rig) add(t *testing.T, in web.CameraInput) {
	t.Helper()
	f := r.tested(t, in)
	if f.Result == nil || !f.Result.OK {
		t.Fatalf("the test failed: %q %+v", f.Problem, f.Result)
	}
	if token, ok := r.s.Save(resubmit(f)); !ok {
		bad, _ := r.s.Form("", token)
		t.Fatalf("not saved: %s", bad.Problem)
	}
}

func (r *rig) saved(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load(r.path, false)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAFirstCameraMakesTheSettingsFile(t *testing.T) {
	r := newRig(t)
	if r.s.HasCamera() {
		t.Fatal("an empty folder has a camera")
	}
	r.add(t, input())
	c := r.saved(t)
	if len(c.Cameras) != 1 {
		t.Fatalf("cameras: %d", len(c.Cameras))
	}
	cam := c.Cameras[0]
	small, _ := url.Parse(cam.URL)
	large, _ := url.Parse(cam.LargeURL)
	if small.Path != "/Preview_01_sub" || large.Path != "/Preview_01_main" || cam.Brand != brandReolink || cam.FPS != 5 || cam.Transport != "tcp" {
		t.Errorf("saved as %s, %s, %s", small.Path, large.Path, cam.Brand)
	}
	if p, _ := small.User.Password(); p != secret || small.Host != "192.168.1.40" {
		t.Error("the password or host did not come through the address")
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(r.path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, %v", st.Mode(), err)
		}
	}
	if len(r.box.cams) != 1 || r.box.cams[0] != cam {
		t.Error("the box was not given the camera as saved")
	}
}

func TestTheSizesDecideWhichStreamIsLarge(t *testing.T) {
	for brand, paths := range map[string][2]string{
		brandAmcrest:   {"/cam/realmonitor?channel=1&subtype=0", "/cam/realmonitor?channel=1&subtype=1"},
		brandHikvision: {"/Streaming/Channels/101", "/Streaming/Channels/102"},
		brandTapo:      {"/stream1", "/stream2"},
		brandReolink:   {"/Preview_01_main", "/Preview_01_sub"},
	} {
		// Each way round: the sizes say, not the path.
		for big := 0; big < 2; big++ {
			r := newRig(t)
			r.probe.streams = map[string][2]int{paths[big]: {2560, 1440}, paths[1-big]: {640, 360}}
			in := input()
			in.Brand = brand
			r.add(t, in)
			cam := r.saved(t).Cameras[0]
			if !strings.HasSuffix(cam.LargeURL, paths[big]) || !strings.HasSuffix(cam.URL, paths[1-big]) {
				t.Errorf("%s with %s the larger: watching the wrong one", brand, paths[big])
			}
		}
	}
}

func TestOneStreamOrTwoAlikeMeansNoLargeStream(t *testing.T) {
	for _, streams := range []map[string][2]int{
		{"/stream1": {1920, 1080}},
		{"/stream1": {640, 360}, "/stream2": {640, 360}},
	} {
		r := newRig(t)
		r.probe.streams = streams
		in := input()
		in.Brand = brandTapo
		r.add(t, in)
		if cam := r.saved(t).Cameras[0]; cam.URL == "" || cam.LargeURL != "" {
			t.Error("want one stream only")
		}
	}
}

func TestOlderReolinkPathsAreTriedOnlyWhenWorthIt(t *testing.T) {
	r := newRig(t)
	r.probe.streams = map[string][2]int{"/h264Preview_01_main": {2560, 1440}, "/h264Preview_01_sub": {640, 360}}
	r.add(t, input())
	if cam := r.saved(t).Cameras[0]; !strings.HasSuffix(cam.URL, "/h264Preview_01_sub") {
		t.Error("the older paths were not used")
	}
	if n := len(r.probe.take()); n != 4 {
		t.Errorf("looked %d times", n)
	}
	for _, f := range []capture.Failure{capture.FailureRefusedLogin, capture.FailureNoAnswer} {
		r := newRig(t)
		r.probe.streams, r.probe.failure = nil, f
		r.tested(t, input())
		if n := len(r.probe.take()); n != 2 {
			t.Errorf("failure %v: looked %d times, want 2", f, n)
		}
	}
}

func TestFailuresSayWhatToFix(t *testing.T) {
	for f, want := range map[capture.Failure]string{
		capture.FailureRefusedLogin: "refused the user name or password",
		capture.FailureNoStream:     "no stream at that address",
		capture.FailureNoAnswer:     "does not answer",
		capture.FailureNoPicture:    "sent no picture",
	} {
		r := newRig(t)
		r.probe.streams, r.probe.failure = nil, f
		got := r.tested(t, input())
		if got.Result == nil || got.Result.OK || !strings.Contains(got.Result.Failure, want) || !strings.Contains(got.Result.Failure, "Check") {
			t.Errorf("%v: %+v", f, got.Result)
		}
		if _, ok := r.s.Save(resubmit(got)); ok || r.s.HasCamera() {
			t.Error("a camera that failed its test was saved")
		}
	}
}

func TestAKeptPasswordOnlyGoesToTheSameCamera(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	r.probe.take()

	f, err := r.s.Form("Feeder", "")
	if err != nil || f.Address != "192.168.1.40" || f.User != "admin" || !f.HasPassword || f.Brand != brandReolink {
		t.Fatalf("%+v, %v", f, err)
	}
	moved := resubmit(f)
	moved.Address = "203.0.113.9"
	got := r.tested(t, moved)
	if !strings.Contains(got.Problem, "type the password again") || len(r.probe.take()) != 0 {
		t.Fatalf("the password was offered to another address: %q", got.Problem)
	}
	// The same through a pasted address.
	other := resubmit(f)
	other.Brand, other.SmallURL = brandOther, "rtsp://203.0.113.9/x"
	if got = r.tested(t, other); !strings.Contains(got.Problem, "type the password again") || len(r.probe.take()) != 0 {
		t.Fatalf("pasted: %q", got.Problem)
	}
	// Same camera, empty box: the password is kept.
	got = r.tested(t, resubmit(f))
	if got.Result == nil || !got.Result.OK {
		t.Fatalf("%q %+v", got.Problem, got.Result)
	}
	in := resubmit(got)
	in.Name = "Window"
	if _, ok := r.s.Save(in); !ok {
		t.Fatal("not saved")
	}
	cam := r.saved(t).Cameras[0]
	if cam.Name != "Window" || passwordOf(cam.URL) != secret || passwordOf(cam.LargeURL) != secret {
		t.Error("the password was lost by changing the name")
	}
}

func TestAChangeAfterTheTestNeedsAnotherTest(t *testing.T) {
	r := newRig(t)
	f := r.tested(t, input())
	in := resubmit(f)
	in.Address = "192.168.1.41"
	token, ok := r.s.Save(in)
	got, _ := r.s.Form("", token)
	if ok || r.s.HasCamera() || got.Result != nil || !strings.Contains(got.Problem, "Test the camera again") || got.Address != "192.168.1.41" {
		t.Fatalf("saved %v: %+v", ok, got)
	}
}

func TestNamesAreCheckedAndUnique(t *testing.T) {
	r := newRig(t)
	r.add(t, input())
	for name, want := range map[string]string{
		"":                      "Give the camera a name",
		"feeder":                "Another camera has that name",
		"a\nb":                  "hidden characters",
		strings.Repeat("é", 41): "at most 40",
	} {
		f := r.tested(t, input())
		in := resubmit(f)
		in.Name = name
		token, ok := r.s.Save(in)
		got, _ := r.s.Form("", token)
		if ok || !strings.Contains(got.Problem, want) {
			t.Errorf("%q: %v %q", name, ok, got.Problem)
		}
		// The test still stands.
		if got.Result == nil || !got.Result.OK {
			t.Errorf("%q: the test was forgotten", name)
		}
	}
	in := input()
	in.Name = strings.Repeat("é", 40)
	r.add(t, in)
	if err := r.s.Remove("Feeder"); err != nil {
		t.Fatal(err)
	}
	if c := r.saved(t); len(c.Cameras) != 1 || len(r.box.cams) != 1 {
		t.Error("the camera was not removed")
	}
	if err := r.s.Remove("Feeder"); err == nil {
		t.Error("removing a camera twice was accepted")
	}
}

func TestPastedAddresses(t *testing.T) {
	r := newRig(t)
	r.probe.streams = map[string][2]int{"/a": {640, 360}, "/b": {1920, 1080}}
	in := web.CameraInput{Name: "Yard", Brand: brandOther, SmallURL: "rtsp://bob:hunter22@10.0.0.9:8554/b", LargeURL: "rtsp://10.0.0.9:8554/a", Password: ""}
	f := r.tested(t, in)
	if strings.Contains(f.SmallURL, "hunter22") || f.User != "bob" || f.SmallURL != "rtsp://10.0.0.9:8554/b" {
		t.Fatalf("shown %q for %q", f.SmallURL, f.User)
	}
	if _, ok := r.s.Save(resubmit(f)); !ok {
		t.Fatal("not saved")
	}
	cam := r.saved(t).Cameras[0]
	// The sizes decide here too.
	if cam.URL != "rtsp://bob:@10.0.0.9:8554/a" && !strings.HasSuffix(cam.URL, "/a") {
		t.Error("watching the wrong stream")
	}
	if !strings.HasSuffix(cam.LargeURL, "/b") || passwordOf(cam.LargeURL) != "hunter22" {
		t.Error("the large stream or its password is wrong")
	}
	for _, bad := range []string{"http://10.0.0.9/a", "10.0.0.9", "rtsp://bob:pa#ss@10.0.0.9/a", "rtsp://bob:12/34@10.0.0.9/a", "rtsp://bob:a b@10.0.0.9/a", ""} {
		in.SmallURL = bad
		got := r.tested(t, in)
		if got.Problem == "" || strings.Contains(got.Problem, "bob") {
			t.Errorf("%q: %q", bad, got.Problem)
		}
	}
}

func TestAPasswordElsewhereInAnAddressIsNotShown(t *testing.T) {
	r := newRig(t)
	const address = "rtsp://10.0.0.9/user=admin_password=Kx91secret_channel=1.sdp"
	r.probe.streams = map[string][2]int{"/user=admin_password=Kx91secret_channel=1.sdp": {640, 360}}
	f := r.tested(t, web.CameraInput{Name: "Old", Brand: brandOther, SmallURL: address})
	if f.Result == nil || !f.Result.OK || f.SmallURL != "" || !f.KeepSmall {
		t.Fatalf("%+v", f)
	}
	if _, ok := r.s.Save(resubmit(f)); !ok {
		t.Fatal("not saved")
	}
	f, _ = r.s.Form("Old", "")
	if f.SmallURL != "" || !f.KeepSmall {
		t.Fatalf("shown %q", f.SmallURL)
	}
	// An empty box keeps the address.
	f = r.tested(t, resubmit(f))
	if _, ok := r.s.Save(resubmit(f)); !ok {
		t.Fatalf("%q", f.Problem)
	}
	if got := r.saved(t).Cameras[0].URL; got != address {
		t.Error("the address changed")
	}
	if strings.Contains(capture.Redact(address), "Kx91secret") {
		t.Error("the runs page would show it")
	}
}

func TestAddressesOnTheNetwork(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.40": "192.168.1.40", " cam.local:8554 ": "cam.local:8554", "fd00::5": "[fd00::5]", "[fd00::5]:554": "[fd00::5]:554",
	} {
		if got, err := hostPort(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "rtsp://10.0.0.1", "10.0.0.1/path", "u@10.0.0.1", "10.0.0.1:0", "10.0.0.1:99999", "a b", "fe80::1%eth0", "host?x"} {
		if got, err := hostPort(bad); err == nil {
			t.Errorf("%q read as %q", bad, got)
		}
	}
}

func TestSignInLimits(t *testing.T) {
	for _, c := range []struct{ user, password, want string }{
		{"a:b", "x", "colon"},
		{"admin", strings.Repeat("#", 50), "too long"},
		{"admin", "a\nb", "hidden characters"},
	} {
		r := newRig(t)
		in := input()
		in.User, in.Password = c.user, c.password
		if got := r.tested(t, in); !strings.Contains(got.Problem, c.want) {
			t.Errorf("%s: %q", c.want, got.Problem)
		}
	}
}

func TestADraftLastsTenMinutes(t *testing.T) {
	r := newRig(t)
	f := r.tested(t, input())
	r.now = r.now.Add(draftLife)
	if _, ok := r.s.Still(f.Token); ok {
		t.Error("the picture outlived its draft")
	}
	in := resubmit(f)
	token, ok := r.s.Save(in)
	got, _ := r.s.Form("", token)
	if ok || !strings.Contains(got.Problem, "too old") {
		t.Fatalf("%v %q", ok, got.Problem)
	}
	for i := 0; i < draftMax+5; i++ {
		r.s.Test(context.Background(), input())
	}
	if len(r.s.drafts) > draftMax {
		t.Errorf("%d drafts kept", len(r.s.drafts))
	}
}

func TestASaveThatFailsChangesNothing(t *testing.T) {
	r := newRig(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	os.WriteFile(blocker, []byte("x"), 0o600)
	r.s.o.Path = filepath.Join(blocker, "lifercam.json")
	f := r.tested(t, input())
	token, ok := r.s.Save(resubmit(f))
	got, _ := r.s.Form("", token)
	if ok || r.s.HasCamera() || r.box.applies != 0 || got.Problem == "" || strings.Contains(got.Problem, secret) {
		t.Fatalf("%v %q", ok, got.Problem)
	}
	if err := r.s.SetNaming(0.9, 60); err == nil || r.s.NameMin() != 0.5 || r.box.refreshes != 0 {
		t.Error("naming changed though it was not saved")
	}
	if err := r.s.SetPlace("US", "US-OK"); err == nil || r.place.country != "" {
		t.Error("the place changed though it was not saved")
	}
}

func TestABrokenSettingsFileIsLeftAlone(t *testing.T) {
	r := newRig(t)
	broken := []byte(`{"cameras": [ "` + secret)
	os.WriteFile(r.path, broken, 0o600)
	err := r.s.SetNaming(0.9, 60)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("%v", err)
	}
	if now, _ := os.ReadFile(r.path); !bytes.Equal(now, broken) {
		t.Error("the file was written over")
	}
}

func TestNamingAndPlaceAreSavedAndUsedAtOnce(t *testing.T) {
	r := newRig(t)
	if err := r.s.SetNaming(0.8, 120); err != nil {
		t.Fatal(err)
	}
	sure, gap := r.s.Naming()
	if c := r.saved(t); c.NameMin != 0.8 || c.VisitGapSeconds != 120 || sure != 0.8 || gap != 120 || r.box.refreshes != 1 {
		t.Errorf("%v %v, refreshed %d times", sure, gap, r.box.refreshes)
	}
	if r.s.SetNaming(0.55, 60) == nil || r.s.SetNaming(0.8, 7) == nil {
		t.Error("a value not offered was accepted")
	}

	if err := r.s.SetPlace("US", "US-OK"); err != nil {
		t.Fatal(err)
	}
	if c := r.saved(t); c.Country != "US" || c.State != "US-OK" || r.place.state != "US-OK" || r.box.refreshes != 2 {
		t.Errorf("%s %s, refreshed %d", c.Country, c.State, r.box.refreshes)
	}
	v := r.s.Overview().Place
	if v.Area != "Oklahoma" || v.Current != "US|US-OK" || len(v.Groups) != 2 || v.Groups[0].Name != "United States" || v.Groups[0].Choices[0].Name != "United States (whole country)" {
		t.Errorf("%+v", v)
	}
	r.place.err = fmt.Errorf("x: %w", birdid.ErrNotInPack)
	if err := r.s.SetPlace("US", "US-TX"); err == nil || !strings.Contains(err.Error(), "nothing was changed") || r.saved(t).State != "US-OK" {
		t.Errorf("%v", err)
	}
	r.place.err = &fs.PathError{Op: "open", Path: "places.pack", Err: fs.ErrNotExist}
	if err := r.s.SetPlace("US", "US-OK"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("%v", err)
	}
	if r.s.SetPlace("US", "CA-ON") == nil {
		t.Error("a state of another country was accepted")
	}
}

func TestOnlyOneCameraIsWatchedWhenAskedFor(t *testing.T) {
	r := newRig(t)
	r.s.only = "Feeder"
	r.add(t, input())
	in := input()
	in.Name = "Pond"
	r.add(t, in)
	if len(r.box.cams) != 1 || r.box.cams[0].Name != "Feeder" {
		t.Errorf("watching %d cameras", len(r.box.cams))
	}
}

func TestFallingBehindIsSaidWhileACameraWatches(t *testing.T) {
	r := newRig(t)
	at := func(state string, dropped int64) []string {
		r.box.health = []box.Health{{Name: "Feeder", State: state, Dropped: dropped}}
		r.now = r.now.Add(sampleEvery)
		r.s.Sample()
		return r.s.Overview().Box.Behind
	}
	if b := at(box.Watching, 0); len(b) != 0 {
		t.Error(b)
	}
	if b := at(box.Watching, 100); len(b) != 1 {
		t.Error("not said")
	}
	if b := at(box.Watching, 100); len(b) != 0 {
		t.Error("still said after it stopped")
	}
	if b := at(box.NoPicture, 200); len(b) != 0 {
		t.Error("said of a camera with no picture")
	}
}

// ---- through the pages, with the real box ----

type deadFinder struct{}

func (deadFinder) Find(context.Context, []byte, float64) ([]core.Detection, error) { return nil, nil }

type noNamer struct{}

func (noNamer) Name(context.Context, []*image.RGBA) ([]core.Candidate, error) { return nil, nil }

type noSink struct{}

func (noSink) Track(core.Track, string) error { return nil }
func (noSink) Visit(core.Visit, bool) error   { return nil }

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestThePasswordNeverComesBack(t *testing.T) {
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	old := slog.Default()
	slog.SetDefault(log)
	defer slog.SetDefault(old)

	opened := make(chan struct{}, 16)
	bx := box.New(box.Deps{
		// The camera fails with the whole address in its error, as ffmpeg would.
		Open: func(_ context.Context, cam config.Camera) (box.Frames, error) {
			select {
			case opened <- struct{}{}:
			default:
			}
			return nil, errors.New("could not open " + cam.URL + ": Connection refused")
		},
		Finder: deadFinder{}, Namer: noNamer{}, Sink: noSink{}, Log: log,
	})
	defer bx.Close()
	r := newRig(t)
	cfg, _ := config.Load(r.path, true)
	sup := New(Options{Path: r.path, Config: cfg, Box: bx, Place: r.place, Prober: r.probe, Log: log})
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer((&web.Server{Store: st, Setup: sup, Health: func() any { return bx.Health() }}).Handler())
	defer srv.Close()

	var seen strings.Builder
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path string, form url.Values) (int, string, string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", srv.URL)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		fmt.Fprintln(&seen, resp.Header, string(body))
		if strings.HasPrefix(path, "/settings") && resp.StatusCode != http.StatusMethodNotAllowed && resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s may be kept by the browser", method, path)
		}
		if strings.Contains(string(body), "could not be finished") {
			t.Errorf("%s was cut short:\n%s", path, body)
		}
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}

	do("GET", "/settings", nil)
	do("GET", "/settings/camera", nil)
	form := url.Values{"name": {"Feeder"}, "brand": {brandReolink}, "address": {"192.168.1.40"}, "user": {"admin"}, "password": {secret}}
	code, next, _ := do("POST", "/settings/camera/test", form)
	if code != 303 || !strings.HasPrefix(next, "/settings/camera?draft=") {
		t.Fatalf("test: %d %q", code, next)
	}
	token := strings.TrimPrefix(next, "/settings/camera?draft=")
	_, _, body := do("GET", next, nil)
	for _, w := range []string{"The camera answered", "3840 × 2160", "640 × 360", "Add this camera", "Sound: yes"} {
		if !strings.Contains(body, w) {
			t.Errorf("the result lacks %q", w)
		}
	}
	if code, _, pic := do("GET", "/settings/camera/still?token="+token, nil); code != 200 || !strings.HasPrefix(pic, "\xff\xd8") {
		t.Errorf("still: %d", code)
	}
	form.Set("password", "")
	form.Set("token", token)
	if code, next, _ = do("POST", "/settings/camera/save", form); code != 303 || next != "/settings/camera/where?name=Feeder" {
		t.Fatalf("save: %d %q", code, next)
	}
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the camera was never opened")
	}
	for deadline := time.Now().Add(5 * time.Second); bx.Health()[0].Failure == ""; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the failure was never recorded")
		}
	}
	_, _, body = do("GET", "/settings?done=added", nil)
	for _, w := range []string{"The camera is added.", "Feeder", "Not connected", "the camera does not answer", "Where the bird lists come from"} {
		if !strings.Contains(body, w) {
			t.Errorf("settings lacks %q", w)
		}
	}
	_, _, body = do("GET", "/settings/camera?name=Feeder", nil)
	for _, w := range []string{"Leave empty to keep the current password", `value="192.168.1.40"`, `value="admin"`, "Remove Feeder? Its visits and pictures stay."} {
		if !strings.Contains(body, w) {
			t.Errorf("change lacks %q", w)
		}
	}
	// Step 2 of adding: the box editor, the large stream ticked.
	_, _, body = do("GET", "/settings/camera/where?name=Feeder", nil)
	for _, w := range []string{"Step 2 of 2: Where to look", `name="fromlarge" value="1" checked`, "Skip: look at the whole picture"} {
		if !strings.Contains(body, w) {
			t.Errorf("step 2 lacks %q", w)
		}
	}
	if code, _, _ := do("GET", "/settings/camera/where?name=nobody", nil); code != 404 {
		t.Errorf("step 2 for no camera: %d", code)
	}
	// Changing a camera still ends on Settings, with no step 2.
	change := url.Values{"original": {"Feeder"}, "name": {"Feeder"}, "brand": {brandReolink}, "address": {"192.168.1.40"}, "user": {"admin"}}
	_, again, _ := do("POST", "/settings/camera/test", change)
	change.Set("token", strings.TrimPrefix(again, "/settings/camera?draft="))
	if code, next, _ := do("POST", "/settings/camera/save", change); code != 303 || next != "/settings?done=saved" {
		t.Fatalf("change: %d %q", code, next)
	}
	// Tests that fail, with the password typed.
	for _, change := range []url.Values{
		{"address": {"bad address"}}, {"brand": {brandOther}, "smallurl": {"http://admin:" + secret + "@x/"}},
		{"brand": {brandOther}, "smallurl": {"rtsp://admin:" + secret + "@192.168.1.40/a"}},
	} {
		f := url.Values{"name": {"Two"}, "brand": {brandTapo}, "address": {"192.168.1.40"}, "user": {"admin"}, "password": {secret}}
		for k, v := range change {
			f[k] = v
		}
		_, next, _ := do("POST", "/settings/camera/test", f)
		do("GET", next, nil)
	}
	do("GET", "/status.json", nil)
	do("GET", "/", nil)
	do("GET", "/runs", nil)

	// GET never acts, and another site's form is refused.
	for _, p := range []string{"/settings/place", "/settings/naming", "/settings/camera/test", "/settings/camera/save", "/settings/camera/remove"} {
		if code, _, _ := do("GET", p, nil); code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", p, code)
		}
		req, _ := http.NewRequest("POST", srv.URL+p, strings.NewReader("name=Feeder"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "http://evil.example")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s from elsewhere: %d", p, resp.StatusCode)
		}
	}
	if code, next, _ := do("POST", "/settings/naming", url.Values{"sure": {"0.9"}, "gap": {"60"}}); code != 303 || next != "/settings?done=naming" {
		t.Errorf("naming: %d %q", code, next)
	}
	if code, next, _ := do("POST", "/settings/place", url.Values{"place": {"US|US-OK"}}); code != 303 || next != "/settings?done=place" {
		t.Errorf("place: %d %q", code, next)
	}
	saved, err := config.Load(r.path, false)
	if err != nil || len(saved.Cameras) != 1 || passwordOf(saved.Cameras[0].URL) != secret {
		t.Fatalf("the password is not in the settings file: %v", err)
	}
	if code, _, _ := do("POST", "/settings/camera/remove", url.Values{"name": {"Feeder"}}); code != 303 {
		t.Errorf("remove: %d", code)
	}
	bx.Close()

	inURL := url.UserPassword("", secret).String()[1:]
	for _, spelled := range []string{secret, inURL, url.QueryEscape(secret), url.PathEscape(secret), "Zq7", "Lm/9"} {
		if strings.Contains(seen.String(), spelled) {
			t.Errorf("a response holds the password as %q", spelled)
		}
		if strings.Contains(logs.String(), spelled) {
			t.Errorf("the log holds the password as %q", spelled)
		}
	}
	if !strings.Contains(logs.String(), "the camera has no picture") {
		t.Error("the log was not being watched")
	}
}

func TestHowLongPicturesAreKeptIsSavedWithoutRestartingCameras(t *testing.T) {
	r := newRig(t)
	if r.s.KeepPictureDays() != config.NewKeepPictureDays || r.s.KeepUnnamedDays() != config.NewKeepUnnamedDays {
		t.Fatalf("a first start keeps %d and %d days", r.s.KeepPictureDays(), r.s.KeepUnnamedDays())
	}
	if err := r.s.SetKeeping(30, 3); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || c.KeepPictureDays != 30 || r.s.KeepPictureDays() != 30 || r.s.Overview().KeepDays != 30 ||
		c.KeepUnnamedDays != 3 || r.s.KeepUnnamedDays() != 3 || r.s.Overview().KeepUnnamedDays != 3 {
		t.Fatalf("saved %v %v, in force %d", c, err, r.s.KeepPictureDays())
	}
	for _, bad := range []int{-1, config.MaxKeepPictureDays + 1} {
		if err := r.s.SetKeeping(bad, 0); err == nil || r.s.KeepPictureDays() != 30 {
			t.Errorf("%d days: %v", bad, err)
		}
	}
	if r.box.applies != 0 || r.box.refreshes != 0 {
		t.Errorf("the cameras were touched: %d %d", r.box.applies, r.box.refreshes)
	}
}

func TestANumberOfDaysForBirdsNotNamedThatCannotBeUsedIsRefused(t *testing.T) {
	r := newRig(t)
	for _, bad := range []int{-1, config.MaxKeepUnnamedDays + 1} {
		if err := r.s.SetKeeping(0, bad); err == nil || r.s.KeepUnnamedDays() != config.NewKeepUnnamedDays {
			t.Errorf("%d days was taken", bad)
		}
	}
}

func TestTheClipSettingsAreSavedWithoutRestartingCameras(t *testing.T) {
	r := newRig(t)
	if err := r.s.SetClips(true, 50, 7, nil); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(r.path, false)
	if err != nil || !c.Clips || c.ClipMaxGB != 50 || c.KeepClipDays != 7 {
		t.Fatalf("saved %v %v", c, err)
	}
	o := r.s.Overview()
	if on, gb, days := r.s.Clips(); !on || gb != 50 || days != 7 || !o.Clips || o.ClipMaxGB != 50 || o.ClipDays != 7 {
		t.Errorf("in force %v %v %d", on, gb, days)
	}
	for _, bad := range []struct {
		gb   float64
		days int
	}{{0, 0}, {2001, 0}, {math.NaN(), 0}, {20, -1}, {20, config.MaxKeepClipDays + 1}} {
		if err := r.s.SetClips(false, bad.gb, bad.days, nil); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if on, gb, _ := r.s.Clips(); !on || gb != 50 {
		t.Error("a refused value changed something")
	}
	if r.box.applies != 0 || r.box.refreshes != 0 {
		t.Errorf("the cameras were touched: %d %d", r.box.applies, r.box.refreshes)
	}
}
