package listen

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/sound"
)

func TestFFmpegArgumentsForEachKindOfAddress(t *testing.T) {
	for _, c := range []struct {
		cam  Camera
		want string // from the first word after -loglevel error to the input
	}{
		{Camera{URL: "rtsp://u:p@mic/a"}, "-rtsp_transport tcp -timeout 10000000 -i rtsp://u:p@mic/a"},
		{Camera{URL: "RTSPS://mic/a", Transport: "udp"}, "-rtsp_transport udp -timeout 10000000 -i RTSPS://mic/a"},
		{Camera{URL: "http://mic:8000/a.mp3", Transport: "tcp"}, "-i http://mic:8000/a.mp3"},
		{Camera{URL: "https://mic/a"}, "-i https://mic/a"},
		{Camera{URL: "alsa:default"}, "-f alsa -i default"},
		{Camera{URL: "alsa:plughw:CARD=Device,DEV=0", Transport: "tcp"}, "-f alsa -i plughw:CARD=Device,DEV=0"},
	} {
		args := ffmpegArgs(c.cam)
		got := strings.Join(args, " ")
		head := "-hide_banner -nostdin -loglevel error "
		tail := " -map 0:a:0 -vn -af aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono -f s16le -flush_packets 1 pipe:1"
		if got != head+c.want+tail {
			t.Errorf("%s:\n %s", c.cam.URL, got)
		}
		if strings.HasPrefix(c.cam.URL, "alsa:") && (slices.Contains(args, "-rtsp_transport") || slices.Contains(args, "-timeout")) {
			t.Errorf("rtsp options went to alsa: %s", got)
		}
	}
}

func TestAMicIsListenedToAndSpokenOfAsAMicrophone(t *testing.T) {
	r := newRig(t, nil)
	e := r.h.Open(context.Background(), Camera{Name: "yard", URL: "alsa:default", Mic: true}, func(s string) string { return s })
	defer e.Close()
	s := r.next()
	if why := e.Health().Why; why != "waiting for the microphone's sound" {
		t.Errorf("why %q", why)
	}
	send(s, hops(2, true))
	send(s, hops(3, false))
	eventually(t, "a bird is heard", func() bool { return len(r.runs()) > 0 })
	if h := e.Health(); h.State != Listening {
		t.Errorf("health %+v", h)
	}
	close(s.ch)
	eventually(t, "the stop is logged", func() bool { return strings.Contains(r.logs.String(), "the microphone's sound stopped") })
}

// A sound stream over http, read by the real ffmpeg.
func TestFFmpegReadsASoundStreamOverHTTP(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	runFFmpeg(t, "-f", "lavfi", "-i", "sine=frequency=2000:sample_rate=16000:duration=3", filepath.Join(dir, "tone.wav"))
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	s, err := ffmpegOpener("ffmpeg")(context.Background(), Camera{URL: srv.URL + "/tone.wav", Transport: "tcp", Mic: true})
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, s)
	if werr := s.Wait(); err != nil || werr != nil || n != 2*sound.SampleRate*3 {
		t.Errorf("%d bytes, %v, %v", n, err, werr)
	}
}
