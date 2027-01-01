package models

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The manifest built in is well formed, and says of every file what the fetch
// and the release rely on.
func TestTheBuiltInManifest(t *testing.T) {
	m, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	needed := map[string]string{}
	for _, f := range m.Files {
		if f.Needed {
			needed[f.Path] = f.Part
		}
		if (f.Part == Sound) != strings.HasPrefix(f.Path, "sound/") {
			t.Errorf("%s is in the part %s", f.Path, f.Part)
		}
	}
	for _, p := range []string{"yolox_s.onnx", "bioclip2_vision_int8.onnx", "bioclip2_text_v2026.f32", "bioclip2_labels_v2026.json", "bird_names_v2026.json", "places.pack"} {
		if needed[p] != Images {
			t.Errorf("%s is not a needed picture file", p)
		}
	}
	for _, p := range []string{"sound/perch_v2_backbone_f32.onnx", "sound/head_birds_f16.onnx", "sound/perch-avilist.json"} {
		if needed[p] != Sound {
			t.Errorf("%s is not a needed sound file", p)
		}
	}
	for _, d := range m.Downloads {
		if d.Bytes >= 2<<30 {
			t.Errorf("%s is too large for a release", d.Name)
		}
		if d.From == FromRelease {
			want := "https://github.com/chasem12345/LiferCam/releases/download/models-" + m.Edition + "/" + d.Name
			if d.URL != want {
				t.Errorf("%s is fetched from %s, want %s", d.Name, d.URL, want)
			}
		}
	}
}

// The bird finder comes from its publisher, as it is, and in no file of ours.
func TestYoloxComesFromItsPublisher(t *testing.T) {
	m, err := BuiltIn()
	if err != nil {
		t.Fatal(err)
	}
	const sum = "c5c2d13e59ae883e6af3b45daea64af4833a4951c92d116ec270d9ddbe998063"
	i := slices.IndexFunc(m.Files, func(f File) bool { return f.Path == "yolox_s.onnx" })
	if i < 0 {
		t.Fatal("no yolox_s.onnx")
	}
	f := m.Files[i]
	if f.SHA256 != sum || f.Bytes != 35858002 {
		t.Errorf("yolox_s.onnx: %d bytes, %s", f.Bytes, f.SHA256)
	}
	j := slices.IndexFunc(m.Downloads, func(d Download) bool { return d.Name == f.Download })
	d := m.Downloads[j]
	if d.From != FromUpstream || d.Kind != Plain || d.SHA256 != sum ||
		d.URL != "https://github.com/Megvii-BaseDetection/YOLOX/releases/download/0.1.1rc0/yolox_s.onnx" {
		t.Errorf("yolox_s.onnx is fetched as %+v", d)
	}
}

// ---- a stand-in release ----

var content = map[string]string{
	"finder.onnx":         strings.Repeat("finder ", 1000),
	"namer.onnx":          strings.Repeat("namer ", 5000),
	"NOTICE.txt":          "the notice",
	"sound/ear.onnx":      strings.Repeat("ear ", 3000),
	"sound/ear-list.json": `{"ears":true}`,
}

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type entry struct {
	name, body string
	kind       byte
	link       string
}

func tarOf(t *testing.T, gz bool, entries ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}
		if e.kind != 0 {
			h.Typeflag, h.Linkname, h.Size = e.kind, e.link, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			w.Write([]byte(e.body))
		}
	}
	w.Close()
	if !gz {
		return b.Bytes()
	}
	var z bytes.Buffer
	g := gzip.NewWriter(&z)
	g.Write(b.Bytes())
	g.Close()
	return z.Bytes()
}

func file(name string) entry { return entry{name: name, body: content[name]} }

type standIn struct {
	*httptest.Server
	m *Manifest

	mu    sync.Mutex
	serve map[string][]byte
	asked []string
	// answer, when set, answers in place of serving.
	answer func(w http.ResponseWriter, r *http.Request, body []byte) bool
}

// newStandIn serves a finder by itself and two tars, with a manifest that says
// what they hold.
func newStandIn(t *testing.T) *standIn {
	t.Helper()
	s := &standIn{serve: map[string][]byte{
		"finder.onnx": []byte(content["finder.onnx"]),
		"images.tgz":  tarOf(t, true, file("namer.onnx"), file("NOTICE.txt")),
		"sound.tar":   tarOf(t, false, file("sound/ear.onnx"), file("sound/ear-list.json")),
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		s.mu.Lock()
		s.asked = append(s.asked, name)
		body, ok := s.serve[name]
		answer := s.answer
		s.mu.Unlock()
		if r.UserAgent() != "LiferCam/test" {
			t.Errorf("User-Agent %q", r.UserAgent())
		}
		if answer != nil && answer(w, r, body) {
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(s.Close)
	m := &Manifest{Edition: "test"}
	add := func(name, kind, from, url string) {
		b := s.serve[name]
		m.Downloads = append(m.Downloads, Download{Name: name, Kind: kind, From: from, URL: url, Bytes: int64(len(b)), SHA256: sha(b)})
	}
	add("finder.onnx", Plain, FromUpstream, s.URL+"/finder.onnx")
	add("images.tgz", TarGz, FromRelease, "http://release.invalid/images.tgz")
	add("sound.tar", Tar, FromRelease, "http://release.invalid/sound.tar")
	for _, f := range []struct {
		path, part, in string
		needed         bool
	}{
		{"finder.onnx", Images, "finder.onnx", true},
		{"namer.onnx", Images, "images.tgz", true},
		{"NOTICE.txt", Images, "images.tgz", false},
		{"sound/ear.onnx", Sound, "sound.tar", true},
		{"sound/ear-list.json", Sound, "sound.tar", true},
	} {
		m.Files = append(m.Files, File{Path: f.path, Part: f.part, Download: f.in, Needed: f.needed,
			Bytes: int64(len(content[f.path])), SHA256: sha([]byte(content[f.path]))})
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if s.m, err = Parse(raw); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *standIn) fetcher(dir string) *Fetcher {
	return &Fetcher{Dir: dir, Manifest: s.m, UserAgent: "LiferCam/test", ReleaseURL: s.URL + "/",
		Retries: []time.Duration{time.Millisecond, time.Millisecond}, Log: slog.New(slog.DiscardHandler)}
}

func (s *standIn) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// holds are the files of a folder, with what is in them.
func holds(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(dir, func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			b, _ := os.ReadFile(p)
			out[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	return out
}

func same(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := holds(t, dir)
	for name, body := range want {
		if got[name] != body {
			t.Errorf("%s: %d bytes there, want %d", name, len(got[name]), len(body))
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s is there and should not be", name)
		}
	}
}

func put(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fetch is what a start does with one part.
func fetch(f *Fetcher, part string) error {
	return f.Fetch(context.Background(), Wrong(f.Dir, f.Manifest.Needed(part, nil)))
}

func TestFetchesThePicturesAndNotTheSound(t *testing.T) {
	s := newStandIn(t)
	dir := filepath.Join(t.TempDir(), "models") // not there yet
	f := s.fetcher(dir)
	if err := fetch(f, Images); err != nil {
		t.Fatal(err)
	}
	same(t, dir, map[string]string{"finder.onnx": content["finder.onnx"], "namer.onnx": content["namer.onnx"], "NOTICE.txt": content["NOTICE.txt"]})
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx", "images.tgz"}) {
		t.Errorf("asked for %v: the sound part is not wanted with sound off", got)
	}
	if done, total := f.Progress(); done != total || total == 0 {
		t.Errorf("progress %d of %d", done, total)
	}
	if err := fetch(f, Sound); err != nil {
		t.Fatal(err)
	}
	if got := holds(t, dir); got["sound/ear.onnx"] != content["sound/ear.onnx"] || got["sound/ear-list.json"] == "" {
		t.Errorf("the sound files are not there")
	}
}

func TestFilesThereAreNotAskedFor(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	// As copied by hand, without the notice.
	put(t, dir, "finder.onnx", content["finder.onnx"])
	put(t, dir, "namer.onnx", content["namer.onnx"])
	if err := fetch(s.fetcher(dir), Images); err != nil {
		t.Fatal(err)
	}
	need := s.m.Needed(Images, nil)
	if w := Different(dir, need); len(w) != 0 {
		t.Errorf("different: %s", Names(w))
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("asked for %v", got)
	}
}

func TestOnlyWhatIsMissingIsDownloaded(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	put(t, dir, "namer.onnx", content["namer.onnx"])
	if err := fetch(s.fetcher(dir), Images); err != nil {
		t.Fatal(err)
	}
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx"}) {
		t.Errorf("asked for %v", got)
	}
}

// An older edition's file is replaced, and kept beside the new one.
func TestAFileThatDiffersIsKeptAside(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	put(t, dir, "finder.onnx", content["finder.onnx"])
	put(t, dir, "namer.onnx", "an older namer")
	if err := fetch(s.fetcher(dir), Images); err != nil {
		t.Fatal(err)
	}
	same(t, dir, map[string]string{"finder.onnx": content["finder.onnx"], "namer.onnx": content["namer.onnx"],
		"namer.onnx.old": "an older namer", "NOTICE.txt": content["NOTICE.txt"]})
}

// Nothing is put in place, and what was there stays, whatever is wrong with a
// download: also the finder, which arrived whole before the tar did not.
func TestABadDownloadChangesNothing(t *testing.T) {
	good := func(t *testing.T) []entry { return []entry{file("namer.onnx"), file("NOTICE.txt")} }
	flipped := []byte(content["namer.onnx"])
	flipped[10] ^= 1
	for name, c := range map[string]struct {
		// served replaces images.tgz; inManifest says the manifest's checksum
		// of the tar is changed with it, so that only the tar's content is wrong.
		served     func(t *testing.T) []byte
		inManifest bool
		want       string
	}{
		"wrong checksum": {served: func(t *testing.T) []byte {
			return tarOf(t, true, entry{name: "namer.onnx", body: string(flipped)}, file("NOTICE.txt"))
		}, want: "namer.onnx is not the file"},
		"wrong file in a well formed tar": {served: func(t *testing.T) []byte {
			return tarOf(t, true, entry{name: "namer.onnx", body: string(flipped)}, file("NOTICE.txt"))
		}, inManifest: true, want: "namer.onnx is not the file"},
		"not a tar": {served: func(t *testing.T) []byte { return []byte("<html>sign in to the hotel's network</html>") }, want: "size or checksum"},
		"truncated": {served: func(t *testing.T) []byte { b := tarOf(t, true, good(t)...); return b[:len(b)/2] }, want: "stopped after"},
		"a name that leads out": {served: func(t *testing.T) []byte {
			return tarOf(t, true, append(good(t), entry{name: "../escaped", body: "x"})...)
		}, inManifest: true, want: "not one of its files"},
		"an absolute name": {served: func(t *testing.T) []byte {
			return tarOf(t, true, entry{name: "/namer.onnx", body: content["namer.onnx"]})
		}, inManifest: true, want: "not one of its files"},
		"a symbolic link": {served: func(t *testing.T) []byte {
			return tarOf(t, true, entry{name: "namer.onnx", kind: tar.TypeSymlink, link: "/etc/passwd"})
		}, inManifest: true, want: "link"},
		"a hard link": {served: func(t *testing.T) []byte {
			return tarOf(t, true, file("NOTICE.txt"), entry{name: "namer.onnx", kind: tar.TypeLink, link: "NOTICE.txt"})
		}, inManifest: true, want: "link"},
		"a file twice": {served: func(t *testing.T) []byte {
			return tarOf(t, true, append(good(t), file("namer.onnx"))...)
		}, inManifest: true, want: "not one of its files"},
		"a file short": {served: func(t *testing.T) []byte { return tarOf(t, true, file("NOTICE.txt")) }, inManifest: true, want: "does not hold namer.onnx"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandIn(t)
			b := c.served(t)
			s.serve["images.tgz"] = b
			if c.inManifest {
				s.m.Downloads[1].Bytes, s.m.Downloads[1].SHA256 = int64(len(b)), sha(b)
			}
			top := t.TempDir()
			dir := filepath.Join(top, "models")
			put(t, dir, "namer.onnx", "what was there")
			err := fetch(s.fetcher(dir), Images)
			if err == nil {
				t.Fatal("no error")
			}
			// A download cut or changed on the way may be told by either sign.
			if !strings.Contains(err.Error(), c.want) && !strings.Contains(err.Error(), "size or checksum") && !strings.Contains(err.Error(), "stopped after") {
				t.Errorf("error %q, want %q in it", err, c.want)
			}
			// A part may stay, for the next try.
			os.Remove(filepath.Join(dir, tempPrefix+"images.tgz.part"))
			same(t, top, map[string]string{"models/namer.onnx": "what was there"})
		})
	}
}

func TestNotFoundIsSaidAndNotTriedAgain(t *testing.T) {
	s := newStandIn(t)
	delete(s.serve, "images.tgz")
	dir := t.TempDir()
	err := fetch(s.fetcher(dir), Images)
	if err == nil || !strings.Contains(err.Error(), "images.tgz") || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("error %v", err)
	}
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx", "images.tgz"}) {
		t.Errorf("asked for %v", got)
	}
	same(t, dir, map[string]string{})
}

func TestAServerFaultIsTriedAgain(t *testing.T) {
	s := newStandIn(t)
	faults := 2
	s.answer = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if r.URL.Path != "/finder.onnx" || faults == 0 {
			return false
		}
		faults--
		if faults == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return true
		}
		// Says its length, and stops half way.
		w.Header().Set("Content-Length", "7000")
		w.Write(body[:3000])
		return true
	}
	dir := t.TempDir()
	if err := fetch(s.fetcher(dir), Images); err != nil {
		t.Fatal(err)
	}
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx", "finder.onnx", "finder.onnx", "images.tgz"}) {
		t.Errorf("asked for %v", got)
	}
}

// GitHub answers with a redirect to the server that holds the file.
func TestARedirectIsFollowed(t *testing.T) {
	s := newStandIn(t)
	s.answer = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.URL.Path != "/finder.onnx" {
			return false
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
		return true
	}
	s.serve["elsewhere"] = s.serve["finder.onnx"]
	if err := fetch(s.fetcher(t.TempDir()), Images); err != nil {
		t.Fatal(err)
	}
}

func TestADownloadThatBringsNothingIsGivenUp(t *testing.T) {
	s := newStandIn(t)
	release := make(chan struct{})
	defer close(release)
	s.answer = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		w.Header().Set("Content-Length", "7000")
		w.Write(body[:100])
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return true
	}
	dir := t.TempDir()
	f := s.fetcher(dir)
	f.Stall, f.Retries = 100*time.Millisecond, []time.Duration{}
	err := fetch(f, Images)
	if err == nil || !strings.Contains(err.Error(), "nothing arrived") {
		t.Fatalf("error %v", err)
	}
	// What did arrive is kept for the next try.
	same(t, dir, map[string]string{tempPrefix + "finder.onnx.part": content["finder.onnx"][:100]})
}

func TestAFolderThatCannotBeWrittenIsSaidBeforeDownloading(t *testing.T) {
	if os.Getuid() <= 0 {
		t.Skip("needs a user the file modes hold for")
	}
	s := newStandIn(t)
	dir := t.TempDir()
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	err := fetch(s.fetcher(dir), Images)
	if err == nil || !strings.Contains(err.Error(), "cannot be written to") {
		t.Fatalf("error %v", err)
	}
	if got := s.requests(); len(got) != 0 {
		t.Errorf("asked for %v", got)
	}
}

func TestOldLeftoversAreRemoved(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	put(t, dir, tempPrefix+"old", "half a file")
	put(t, dir, "sound/"+tempPrefix+"old", "half a file")
	put(t, dir, tempPrefix+"new", "another fetch's")
	long := time.Now().Add(-24 * time.Hour)
	os.Chtimes(filepath.Join(dir, tempPrefix+"old"), long, long)
	os.Chtimes(filepath.Join(dir, "sound", tempPrefix+"old"), long, long)
	if err := fetch(s.fetcher(dir), Images); err != nil {
		t.Fatal(err)
	}
	got := holds(t, dir)
	if len(got) != 4 || got[tempPrefix+"new"] == "" {
		t.Errorf("the folder holds %d files", len(got))
	}
}

func TestParseRefusesPathsThatLeadOut(t *testing.T) {
	s := newStandIn(t)
	for _, bad := range []string{"../x", "/x", "sound/../../x", `a\b`, "c:x", "."} {
		m := *s.m
		m.Files = slices.Clone(s.m.Files)
		m.Files[1].Path = bad
		raw, _ := json.Marshal(m)
		if _, err := Parse(raw); err == nil {
			t.Errorf("the path %q was taken", bad)
		}
	}
}

// ---- resuming ----

const finderPart = tempPrefix + "finder.onnx.part"

// ranged serves the finder as a file server does, Range and all, after first has
// had its say. It returns the Range header of every request for it.
func (s *standIn) ranged(first func(n int, w http.ResponseWriter, r *http.Request, body []byte) bool) (ranges func() []string) {
	var mu sync.Mutex
	var seen []string
	s.mu.Lock()
	s.answer = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if r.URL.Path != "/finder.onnx" {
			return false
		}
		mu.Lock()
		n := len(seen)
		seen = append(seen, r.Header.Get("Range"))
		mu.Unlock()
		if first == nil || !first(n, w, r, body) {
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
		}
		return true
	}
	s.mu.Unlock()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// pictures fetches the pictures and checks that they came out right.
func pictures(t *testing.T, f *Fetcher) {
	t.Helper()
	if err := fetch(f, Images); err != nil {
		t.Fatal(err)
	}
	same(t, f.Dir, map[string]string{"finder.onnx": content["finder.onnx"], "namer.onnx": content["namer.onnx"], "NOTICE.txt": content["NOTICE.txt"]})
	if done, total := f.Progress(); done != total {
		t.Errorf("progress %d of %d", done, total)
	}
}

// sendPart promises the whole body and sends the first n bytes of it.
func sendPart(w http.ResponseWriter, body []byte, n int) {
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body[:n])
	w.(http.Flusher).Flush()
}

func TestASlowConnectionIsReplacedAndResumed(t *testing.T) {
	s := newStandIn(t)
	ranges := s.ranged(func(n int, w http.ResponseWriter, r *http.Request, body []byte) bool {
		if n > 0 {
			return false
		}
		sendPart(w, body, 1000)
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}
		return true
	})
	var log bytes.Buffer
	f := s.fetcher(t.TempDir())
	f.Window, f.Slow, f.Retries = 100*time.Millisecond, 2000, []time.Duration{}
	f.Log = slog.New(slog.NewTextHandler(&log, nil))
	start := time.Now()
	pictures(t, f)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
	if got := ranges(); !slices.Equal(got, []string{"", "bytes=1000-"}) {
		t.Errorf("ranges %q", got)
	}
	if n := strings.Count(log.String(), "a download was slow; reconnecting and continuing"); n != 1 {
		t.Errorf("the drop was logged %d times", n)
	}
}

// With no retries at all, a connection that brought bytes and broke is resumed.
func TestACutConnectionIsResumed(t *testing.T) {
	s := newStandIn(t)
	ranges := s.ranged(func(n int, w http.ResponseWriter, _ *http.Request, body []byte) bool {
		if n > 1 {
			return false
		}
		if n == 0 {
			sendPart(w, body, 3500)
		} else {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 3500-%d/%d", len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-3500))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(body[3500:5000])
			w.(http.Flusher).Flush()
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return true
		}
		c.Close()
		return true
	})
	f := s.fetcher(t.TempDir())
	f.Retries = []time.Duration{}
	pictures(t, f)
	if got := ranges(); !slices.Equal(got, []string{"", "bytes=3500-", "bytes=5000-"}) {
		t.Errorf("ranges %q", got)
	}
}

// The stand-in's usual answer is the whole file, whatever is asked.
func TestAServerThatIgnoresRangeStartsAgain(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	put(t, dir, finderPart, content["finder.onnx"][:2000])
	pictures(t, s.fetcher(dir))
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx", "images.tgz"}) {
		t.Errorf("asked for %v", got)
	}
}

// Also through a redirect, as GitHub's.
func TestAPartLeftBehindIsResumed(t *testing.T) {
	s := newStandIn(t)
	ranges := s.ranged(func(n int, w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if n > 0 {
			return false
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
		return true
	})
	var asked string
	answer := s.answer
	s.answer = func(w http.ResponseWriter, r *http.Request, body []byte) bool {
		if r.URL.Path != "/elsewhere" {
			return answer(w, r, body)
		}
		asked = r.Header.Get("Range")
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(content["finder.onnx"]))
		return true
	}
	dir := t.TempDir()
	put(t, dir, finderPart, content["finder.onnx"][:2000])
	pictures(t, s.fetcher(dir))
	if got := ranges(); !slices.Equal(got, []string{"bytes=2000-"}) || asked != "bytes=2000-" {
		t.Errorf("ranges %q, after the redirect %q", got, asked)
	}
}

// A part that is whole already asks for nothing.
func TestAFinishedPartIsNotAskedFor(t *testing.T) {
	s := newStandIn(t)
	dir := t.TempDir()
	put(t, dir, finderPart, content["finder.onnx"])
	pictures(t, s.fetcher(dir))
	if got := s.requests(); !slices.Equal(got, []string{"images.tgz"}) {
		t.Errorf("asked for %v", got)
	}
}

func TestAStalePartIsThrownAway(t *testing.T) {
	for name, c := range map[string]struct {
		part string
		want []string
	}{
		"wrong bytes":       {strings.Repeat("x", 2000), []string{"bytes=2000-", ""}},
		"wrong and whole":   {strings.Repeat("x", 7000), []string{""}},
		"larger than it is": {strings.Repeat("x", 9000), []string{""}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandIn(t)
			ranges := s.ranged(nil)
			dir := t.TempDir()
			put(t, dir, finderPart, c.part)
			pictures(t, s.fetcher(dir))
			if got := ranges(); !slices.Equal(got, c.want) {
				t.Errorf("ranges %q, want %q", got, c.want)
			}
		})
	}
}

func TestAWrongFileIsFetchedTwiceAtMost(t *testing.T) {
	s := newStandIn(t)
	s.serve["finder.onnx"] = []byte(strings.Repeat("x", 7000))
	dir := t.TempDir()
	err := fetch(s.fetcher(dir), Images)
	if err == nil || !strings.Contains(err.Error(), "size or checksum") {
		t.Fatalf("error %v", err)
	}
	if got := s.requests(); !slices.Equal(got, []string{"finder.onnx", "finder.onnx"}) {
		t.Errorf("asked for %v", got)
	}
	same(t, dir, map[string]string{})
}

// A range that cannot be met, or another than was asked, costs a try.
func TestARangeThatDoesNotFitStartsAgain(t *testing.T) {
	for name, answer := range map[string]func(w http.ResponseWriter){
		"416": func(w http.ResponseWriter) { w.WriteHeader(http.StatusRequestedRangeNotSatisfiable) },
		"another place": func(w http.ResponseWriter) {
			w.Header().Set("Content-Range", "bytes 0-6999/7000")
			w.WriteHeader(http.StatusPartialContent)
		},
		"another size": func(w http.ResponseWriter) {
			w.Header().Set("Content-Range", "bytes 2000-7999/8000")
			w.WriteHeader(http.StatusPartialContent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStandIn(t)
			ranges := s.ranged(func(n int, w http.ResponseWriter, _ *http.Request, _ []byte) bool {
				if n > 0 {
					return false
				}
				answer(w)
				return true
			})
			dir := t.TempDir()
			put(t, dir, finderPart, content["finder.onnx"][:2000])
			pictures(t, s.fetcher(dir))
			if got := ranges(); !slices.Equal(got, []string{"bytes=2000-", ""}) {
				t.Errorf("ranges %q", got)
			}
		})
	}
}

func TestTriesThatBringNothingAreGivenUp(t *testing.T) {
	s := newStandIn(t)
	ranges := s.ranged(func(n int, w http.ResponseWriter, _ *http.Request, _ []byte) bool {
		w.WriteHeader(http.StatusBadGateway)
		return true
	})
	dir := t.TempDir()
	put(t, dir, finderPart, content["finder.onnx"][:2000])
	err := fetch(s.fetcher(dir), Images) // two retries
	if err == nil || !strings.Contains(err.Error(), "502 Bad Gateway") {
		t.Fatalf("error %v", err)
	}
	if got := ranges(); !slices.Equal(got, []string{"bytes=2000-", "bytes=2000-", "bytes=2000-"}) {
		t.Errorf("ranges %q", got)
	}
	same(t, dir, map[string]string{finderPart: content["finder.onnx"][:2000]})
}

// The limit holds for the whole download, however many connections it takes.
func TestTheLimitIsForTheWholeDownload(t *testing.T) {
	s := newStandIn(t)
	s.ranged(func(_ int, w http.ResponseWriter, r *http.Request, body []byte) bool {
		var from int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
		if from > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.WriteHeader(http.StatusPartialContent)
		}
		w.Write(body[from : from+10])
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
		return true // ends short of what it said
	})
	f := s.fetcher(t.TempDir())
	f.Limit = 300 * time.Millisecond
	err := fetch(f, Images)
	if err == nil || !strings.Contains(err.Error(), "not finished after") {
		t.Fatalf("error %v", err)
	}
	if done, _ := f.Progress(); done < 20 {
		t.Errorf("progress %d", done)
	}
}
