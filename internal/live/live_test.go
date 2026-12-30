package live

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lifercam/internal/config"
)

const secretURL = "rtsp://admin:s3cret@10.0.0.9/small"

// fake stands for ffprobe and ffmpeg: a copy writes a playlist, an init segment
// and one segment, then runs until it is stopped or told to fail.
type fake struct {
	mu      sync.Mutex
	starts  []string // the input address of each copy
	args    []string // of the last copy
	running atomic.Int32
	silent  atomic.Bool // writes nothing
	fail    chan error
}

func (f *fake) copy(ctx context.Context, args []string) error {
	out := args[len(args)-1]
	dir := filepath.Dir(out)
	id := strings.TrimSuffix(strings.TrimPrefix(args[slices.Index(args, "-hls_fmp4_init_filename")+1], "init-"), ".mp4")
	f.mu.Lock()
	f.starts = append(f.starts, args[slices.Index(args, "-i")+1])
	f.args = args
	f.mu.Unlock()
	f.running.Add(1)
	defer f.running.Add(-1)
	if !f.silent.Load() {
		for name, text := range map[string]string{"init-" + id + ".mp4": "init", "s" + id + "-0.m4s": "segment",
			"index.m3u8": "#EXTM3U\n#EXT-X-MAP:URI=\"init-" + id + ".mp4\"\n#EXTINF:1.0,\ns" + id + "-0.m4s\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				return err
			}
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-f.fail:
		return err
	}
}

func (f *fake) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.starts) }

type lockedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func newFake(t *testing.T, cams func() []config.Camera, tune func(*Options)) (*Hub, *fake, string, *lockedLog) {
	t.Helper()
	dir := t.TempDir()
	logs := &lockedLog{}
	o := Options{Dir: dir, Cameras: cams, Idle: 300 * time.Millisecond, Wait: time.Second,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(logs, nil))}
	if tune != nil {
		tune(&o)
	}
	h := New(o)
	f := &fake{fail: make(chan error)}
	h.look = func(context.Context, string, string) (kinds, error) { return kinds{"hevc", "aac"}, nil }
	h.copy = f.copy
	t.Cleanup(h.Close)
	return h, f, dir, logs
}

func oneCamera() []config.Camera {
	return []config.Camera{{Name: "feeder", URL: secretURL, LargeURL: "rtsp://admin:s3cret@10.0.0.9/large"}}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not in time: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func filesIn(dir string) []string {
	found, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*"))
	return found
}

func TestSoundAndTheHevcTagAreOnlyAskedForWhereTheyApply(t *testing.T) {
	for _, c := range []struct {
		k           kinds
		sound, hvc1 bool
	}{
		{kinds{"hevc", "aac"}, true, true},
		{kinds{"h264", "aac"}, true, false},
		{kinds{"h264", ""}, false, false},
		{kinds{"hevc", "pcm_mulaw"}, false, true}, // no browser plays it
	} {
		a := args(secretURL, "tcp", "/d/a%b", "1f", c.k)
		j := strings.Join(a, " ")
		if got := strings.Contains(j, "-map 0:a:0? -copyinkf:a"); got != c.sound || strings.Contains(j, "-copyinkf:a") != c.sound {
			t.Errorf("%v: sound mapped %v, want %v", c.k, got, c.sound)
		}
		if got := strings.Contains(j, "-tag:v hvc1"); got != c.hvc1 {
			t.Errorf("%v: hvc1 %v, want %v", c.k, got, c.hvc1)
		}
		for _, want := range []string{"-map 0:v:0", "-c copy", "-hls_segment_type fmp4", "delete_segments", "a%%b"} {
			if !strings.Contains(j, want) {
				t.Errorf("%v: %q is missing", c.k, want)
			}
		}
		// The playlist names its files by name alone, so that they are found
		// beside it wherever the page is served (behind a proxy too): the init
		// segment is given without a folder, ffmpeg lists media segments by name,
		// and no address is put before them.
		if first := a[slices.Index(a, "-hls_fmp4_init_filename")+1]; first != "init-1f.mp4" || strings.Contains(j, "-hls_base_url") {
			t.Errorf("%v: the playlist would not name its files by name alone: %q", c.k, first)
		}
	}
}

func TestOneRelayServesEveryViewerAndStopsWhenNobodyAsks(t *testing.T) {
	h, f, dir, _ := newFake(t, oneCamera, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, age, err := h.Playlist(context.Background(), "feeder", false)
			if err != nil || !strings.Contains(string(data), "#EXTINF") || age < 0 || age > time.Minute {
				t.Errorf("playlist: %q, %v, %v", data, age, err)
			}
		}()
	}
	wg.Wait()
	if f.count() != 1 {
		t.Fatalf("%d copies were started for one stream", f.count())
	}
	eventually(t, "the relay stops", func() bool { return f.running.Load() == 0 })
	eventually(t, "the folder is emptied", func() bool { return len(filesIn(dir)) == 0 })
	// Asked again, it starts again.
	if _, _, err := h.Playlist(context.Background(), "feeder", false); err != nil || f.count() != 2 {
		t.Fatalf("after a stop: %v, %d copies", err, f.count())
	}
}

func TestSmallAndSharpAreRelaysOfTheirOwnStreams(t *testing.T) {
	h, f, _, _ := newFake(t, oneCamera, nil)
	for _, sharp := range []bool{false, true} {
		if _, _, err := h.Playlist(context.Background(), "feeder", sharp); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.starts) != 2 || !strings.HasSuffix(f.starts[0], "/small") || !strings.HasSuffix(f.starts[1], "/large") {
		t.Fatalf("the copies read %d streams", len(f.starts))
	}
}

func TestAChangedAddressStartsTheRelayAgain(t *testing.T) {
	var address atomic.Value
	address.Store(secretURL)
	h, f, _, _ := newFake(t, func() []config.Camera {
		return []config.Camera{{Name: "feeder", URL: address.Load().(string)}}
	}, nil)
	if _, _, err := h.Playlist(context.Background(), "feeder", false); err != nil {
		t.Fatal(err)
	}
	address.Store(secretURL + "2")
	if _, _, err := h.Playlist(context.Background(), "feeder", false); err != nil {
		t.Fatal(err)
	}
	if f.count() != 2 || f.running.Load() != 1 {
		t.Fatalf("%d copies started, %d running", f.count(), f.running.Load())
	}
}

func TestAStreamWithNothingYetAnswersStarting(t *testing.T) {
	h, f, _, _ := newFake(t, oneCamera, func(o *Options) { o.Wait = 150 * time.Millisecond })
	f.silent.Store(true)
	if _, _, err := h.Playlist(context.Background(), "feeder", false); !errors.Is(err, ErrStarting) {
		t.Fatalf("got %v, want ErrStarting", err)
	}
}

func TestAFailedCopyIsStartedAgainAndItsErrorHidesTheCamera(t *testing.T) {
	h, f, _, logs := newFake(t, oneCamera, func(o *Options) { o.Idle = 5 * time.Second })
	if _, _, err := h.Playlist(context.Background(), "feeder", false); err != nil {
		t.Fatal(err)
	}
	f.fail <- errors.New("could not open " + secretURL + " at tcp://10.0.0.9:554 as admin with s3cret")
	eventually(t, "it is started again", func() bool { return f.count() == 2 })
	text := logs.String()
	for _, secret := range []string{"s3cret", "10.0.0.9", "admin"} {
		if strings.Contains(text, secret) {
			t.Errorf("the log gives the camera away (%s): %s", secret, text)
		}
	}
}

func TestOnlyTheRelaysOwnFilesCanBeOpened(t *testing.T) {
	h, _, dir, _ := newFake(t, func() []config.Camera {
		return []config.Camera{{Name: "feeder", URL: secretURL}, {Name: "yard", URL: secretURL + "/y"}}
	}, func(o *Options) { o.Idle = 5 * time.Second })
	data, _, err := h.Playlist(context.Background(), "feeder", false)
	if err != nil {
		t.Fatal(err)
	}
	var seg string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasSuffix(line, ".m4s") {
			seg = line
		}
	}
	f, err := h.Open("feeder", false, seg)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if string(got) != "segment" {
		t.Fatalf("read %q", got)
	}
	outside := filepath.Join(dir, "s0-0.m4s")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "feeder", "small", "s0-1.m4s")
	if err := os.Symlink(outside, link); err != nil {
		t.Logf("no symbolic links here: %v", err)
	}
	for _, name := range []string{"../../s0-0.m4s", "..", "index.m3u8", "s0-1.m4s", "/etc/passwd", "s0-0.m4s", ""} {
		if f, err := h.Open("feeder", false, name); err == nil {
			f.Close()
			t.Errorf("%q was opened", name)
		}
	}
	if f, err := h.Open("yard", false, seg); err == nil {
		f.Close()
		t.Error("another camera's file was opened")
	}
	for _, c := range []struct {
		camera string
		sharp  bool
	}{{"nobody", false}, {"..", false}, {"feeder", true}} {
		if _, err := h.Open(c.camera, c.sharp, seg); !errors.Is(err, ErrNoCamera) {
			t.Errorf("%+v: %v, want no camera", c, err)
		}
		if _, _, err := h.Playlist(context.Background(), c.camera, c.sharp); !errors.Is(err, ErrNoCamera) {
			t.Errorf("%+v playlist: %v, want no camera", c, err)
		}
	}
}

func TestWhatARelayLeftIsRemovedAtStartAndClose(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "feeder", "small")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"index.m3u8", "index.m3u8.tmp", "init-ab.mp4", "sab-3.m4s", "sab-4.m4s.tmp", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(old, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := New(Options{Dir: dir, Cameras: oneCamera, Log: slog.New(slog.DiscardHandler)})
	if left := filesIn(dir); len(left) != 1 || filepath.Base(left[0]) != "notes.txt" {
		t.Fatalf("left at start: %v", left)
	}
	f := &fake{fail: make(chan error)}
	h.look = func(context.Context, string, string) (kinds, error) { return kinds{"h264", ""}, nil }
	h.copy = f.copy
	if _, _, err := h.Playlist(context.Background(), "feeder", false); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if left := filesIn(dir); len(left) != 1 || f.running.Load() != 0 {
		t.Fatalf("after Close: %v, %d running", left, f.running.Load())
	}
	if _, _, err := h.Playlist(context.Background(), "feeder", false); !errors.Is(err, ErrStarting) {
		t.Fatalf("a relay started after Close: %v", err)
	}
}

// mp4 builds a box.
func mp4(kind string, parts ...[]byte) []byte {
	body := slices.Concat(parts...)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, kind...), body...)
}

func TestTheCodecsStringIsReadFromTheInitSegment(t *testing.T) {
	init := func(entries ...[]byte) []byte {
		var traks []byte
		for _, e := range entries {
			traks = append(traks, mp4("trak", mp4("mdia", mp4("minf", mp4("stbl", mp4("stsd", make([]byte, 4), []byte{0, 0, 0, 1}, e)))))...)
		}
		return append(mp4("ftyp", []byte("isom")), mp4("moov", traks)...)
	}
	picture := make([]byte, 78)
	hvcC := mp4("hvcC", []byte{1, 0x01, 0x60, 0, 0, 0, 0xb0, 0, 0, 0, 0, 0, 150})
	avcC := mp4("avcC", []byte{1, 0x64, 0x00, 0x1f})
	// An elementary stream descriptor of AAC-LC at 16 kHz mono.
	esds := mp4("esds", []byte{0, 0, 0, 0,
		3, 0x80, 0x80, 0x80, 22, 0, 1, 0,
		4, 17, 0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		5, 2, 0x14, 0x08})
	sound := mp4("mp4a", make([]byte, 28), esds)
	for want, got := range map[string]string{
		"hvc1.1.6.L150.B0,mp4a.40.2": Codecs(init(mp4("hvc1", picture, hvcC), sound)),
		"avc1.64001f":                Codecs(init(mp4("avc1", picture, avcC))),
		"":                           Codecs([]byte("not an mp4 file")),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if k := parseKinds("codec_name=hevc|codec_type=video\ncodec_name=aac|codec_type=audio\n"); k != (kinds{"hevc", "aac"}) {
		t.Errorf("kinds %+v", k)
	}
}
