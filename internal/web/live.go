package web

// The Live page: each camera as it is now, with its sound. The video is the
// camera's own, copied into HLS by package live; nothing here converts it.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/live"
)

// Live is what the Live page shows: what live.Hub is. A copy that watches no
// camera has none.
type Live interface {
	Cameras() []live.Camera
	State(camera string) string
	Playlist(ctx context.Context, camera string, sharp bool) (data []byte, age time.Duration, err error)
	Open(camera string, sharp bool, name string) (*os.File, error)
	Still(ctx context.Context, camera string) (jpeg []byte, ok bool, err error)
}

func (s *Server) liveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /live", s.livePage)
	mux.HandleFunc("GET /live/player.js", s.livePlayer)
	mux.HandleFunc("GET /live/{camera}/still.jpg", s.liveStill)
	mux.HandleFunc("GET /live/{camera}/{stream}/{file}", s.liveFile)
}

type liveData struct {
	Page
	Watching bool // this copy watches cameras
	Cameras  []liveCamera
}

type liveCamera struct {
	Name, State, Base string
	HasSharp          bool
}

func (s *Server) livePage(w http.ResponseWriter, r *http.Request) {
	page, err := s.page(r, "Live", "live")
	if err != nil {
		fail(w, err)
		return
	}
	d := liveData{Page: page, Watching: s.Live != nil}
	if s.Live != nil {
		for _, c := range s.Live.Cameras() {
			d.Cameras = append(d.Cameras, liveCamera{Name: c.Name, State: c.State,
				Base: "/live/" + url.PathEscape(c.Name) + "/", HasSharp: c.HasSharp})
		}
	}
	render(w, r, liveTmpl, d)
}

func (s *Server) livePlayer(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	io.WriteString(w, playerJS) //nolint:errcheck // the browser has gone
}

// liveState tells the page how the camera is doing, on the answers it asks for
// anyway.
func (s *Server) liveState(w http.ResponseWriter, camera string) {
	if state := s.Live.State(camera); state != "" {
		w.Header().Set("X-Live-State", state)
	}
}

func (s *Server) liveStill(w http.ResponseWriter, r *http.Request) {
	if s.Live == nil {
		http.NotFound(w, r)
		return
	}
	camera := r.PathValue("camera")
	data, ok, err := s.Live.Still(r.Context(), camera)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.liveState(w, camera)
	if !ok {
		http.Error(w, "no picture", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data) //nolint:errcheck // the browser has gone
}

// liveFile serves a relay's playlist and segments. Asking for the playlist is
// what starts the relay and keeps it going.
func (s *Server) liveFile(w http.ResponseWriter, r *http.Request) {
	camera, stream, name := r.PathValue("camera"), r.PathValue("stream"), r.PathValue("file")
	if s.Live == nil || (stream != "small" && stream != "sharp") {
		http.NotFound(w, r)
		return
	}
	sharp := stream == "sharp"
	h := w.Header()
	// Nothing of a live view is worth keeping: a browser would fill its disk.
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if name == "index.m3u8" {
		data, age, err := s.Live.Playlist(r.Context(), camera, sharp)
		if errors.Is(err, live.ErrNoCamera) {
			http.NotFound(w, r)
			return
		}
		s.liveState(w, camera)
		if err != nil {
			h.Set("Retry-After", "1")
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		h.Set("Content-Type", "application/vnd.apple.mpegurl")
		h.Set("X-Live-Age", strconv.FormatFloat(age.Seconds(), 'f', 2, 64))
		w.Write(data) //nolint:errcheck // the browser has gone
		return
	}
	f, err := s.Live.Open(camera, sharp, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	h.Set("Content-Type", "video/mp4")
	if strings.HasSuffix(name, ".mp4") {
		// The player needs to know what is inside before it takes a segment.
		data, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("X-Live-Codecs", live.Codecs(data))
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	http.ServeContent(w, r, name, time.Time{}, f)
}
