package web

// The Sound page: one camera's or microphone's sound as it arrives, drawn as a
// spectrogram, with its filter (internal/soundfilter). The page is given names
// only; no address passes through here.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/soundfilter"
	"lifercam/internal/store"
)

var (
	// ErrNoSource is returned for a name that is no camera or microphone.
	ErrNoSource = errors.New("there is no camera or microphone of that name")
	// ErrManyListeners is returned when no more may listen to a source.
	ErrManyListeners = errors.New("two are listening to this already")
)

// SoundDesk is what the Sound page needs: what setup.Setup is.
type SoundDesk interface {
	SoundSources() []SoundSource
	// SoundWatch gives a source's sound, 32 kHz mono 16-bit little-endian PCM
	// in whole samples, until ctx ends or it is closed.
	SoundWatch(ctx context.Context, name string) (io.ReadCloser, error)
	SoundHeard(name string) []HeardNow
	SetSoundFilter(name string, f config.SoundFilter) error
}

// SoundSource is one camera or microphone on the Sound page.
type SoundSource struct {
	Name, State, Why string
	Mic              bool
	Filter           config.SoundFilter // as saved
}

// HeardNow is a bird heard lately on a source.
type HeardNow struct {
	Species    string
	Start, End time.Time
	P          float64
}

func (s *Server) soundRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /sound", private(s.soundPage))
	mux.HandleFunc("GET /sound/state", private(s.soundState))
	mux.HandleFunc("GET /sound/live", private(s.soundLive))
	mux.HandleFunc("POST /sound/save", private(s.guard(s.soundSave)))
}

type soundData struct {
	Page
	Off                        bool // this copy listens to nothing
	Sources                    []SoundSource
	Chosen                     SoundSource
	Saved                      bool
	Highpass, Lowpass, Denoise []option
}

var denoiseWords = []string{"Off", "Light", "Medium", "Strong"}

// filterOptions are a select's choices, with a value written by hand beside
// those the page offers.
func filterOptions(choices []int, current int, text func(int) string) []option {
	if !slices.Contains(choices, current) {
		choices = append(slices.Clone(choices), current)
		slices.Sort(choices)
	}
	var out []option
	for _, v := range choices {
		out = append(out, option{Value: strconv.Itoa(v), Text: text(v), On: v == current})
	}
	return out
}

func hertz(v int) string {
	if v == 0 {
		return "Off"
	}
	return strconv.Itoa(v) + " Hz"
}

func denoiseText(v int) string {
	if v >= 0 && v < len(denoiseWords) {
		return denoiseWords[v]
	}
	return strconv.Itoa(v)
}

// source is the source called name, or the first there is for "".
func (s *Server) source(name string) (all []SoundSource, chosen SoundSource, ok bool) {
	if s.Sound == nil {
		return nil, SoundSource{}, false
	}
	all = s.Sound.SoundSources()
	for _, v := range all {
		if v.Name == name || name == "" {
			return all, v, true
		}
	}
	return all, SoundSource{}, false
}

func (s *Server) soundPage(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Sound · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	name := r.URL.Query().Get("source")
	all, chosen, ok := s.source(name)
	if !ok && name != "" {
		http.NotFound(w, r)
		return
	}
	d := soundData{Page: pg, Off: len(all) == 0, Sources: all, Chosen: chosen, Saved: r.URL.Query().Get("saved") != "",
		Highpass: filterOptions(config.HighpassChoices, chosen.Filter.HighpassHz, hertz),
		Lowpass:  filterOptions(config.LowpassChoices, chosen.Filter.LowpassHz, hertz),
		Denoise:  filterOptions(config.DenoiseChoices, chosen.Filter.Denoise, denoiseText)}
	render(w, r, soundTmpl, d)
}

// filterFrom reads a filter from a form or an address, starting from def.
func filterFrom(q url.Values, def config.SoundFilter) (config.SoundFilter, error) {
	f := def
	for _, p := range []struct {
		name string
		to   *int
	}{{"highpass", &f.HighpassHz}, {"lowpass", &f.LowpassHz}, {"denoise", &f.Denoise}} {
		if !q.Has(p.name) {
			continue
		}
		n, err := strconv.Atoi(q.Get(p.name))
		if err != nil {
			return def, err
		}
		*p.to = n
	}
	return f, f.Check()
}

func (s *Server) soundSave(w http.ResponseWriter, r *http.Request) {
	_, chosen, ok := s.source(r.PostFormValue("source"))
	if !ok || r.PostFormValue("source") == "" {
		s.refuse(w, r, "That camera or microphone is not in the settings any more.")
		return
	}
	f, err := filterFrom(r.PostForm, chosen.Filter)
	if err != nil {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	if err := s.Sound.SetSoundFilter(chosen.Name, f); err != nil {
		s.refuse(w, r, err.Error())
		return
	}
	redirect(w, r, "/sound?"+url.Values{"source": {chosen.Name}, "saved": {"1"}}.Encode())
}

// soundState is what the page asks every couple of seconds.
func (s *Server) soundState(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("source")
	_, chosen, ok := s.source(name)
	if !ok || name == "" {
		http.NotFound(w, r)
		return
	}
	fe, err := s.Store.Feeder()
	if err != nil {
		fail(w, err)
		return
	}
	type bird struct {
		Name  string `json:"name"`
		Start int64  `json:"start"` // milliseconds since 1970
		End   int64  `json:"end"`
		Sure  string `json:"sure"`
	}
	out := struct {
		State string `json:"state"`
		Why   string `json:"why,omitempty"`
		Now   int64  `json:"now"`
		Heard []bird `json:"heard"`
	}{State: chosen.State, Why: chosen.Why, Now: s.now().UnixMilli(), Heard: []bird{}}
	for _, h := range s.Sound.SoundHeard(name) {
		if fe[h.Species].Answer != store.AnswerNever {
			out.Heard = append(out.Heard, bird{s.name(h.Species), h.Start.UnixMilli(), h.End.UnixMilli(), pct(h.P)})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out) //nolint:errcheck // the browser has gone
}

// soundLive streams a source's sound as s16le at 32 kHz: view=raw as it
// arrives, view=filtered as the model would hear it, view=both the two side by
// side (raw, then filtered, sample by sample), so the page can change over at
// once. The filter is the saved one, or what highpass, lowpass and denoise say,
// which changes nothing but this stream.
func (s *Server) soundLive(w http.ResponseWriter, r *http.Request) {
	// Only this page may open a source: another site's page cannot read the
	// answer, but it could still keep a camera's sound open.
	if (r.Header.Get("Origin") != "" && !sameOrigin(r)) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "LiferCam refused this: it did not come from its own page.", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	view := q.Get("view")
	if view != "raw" && view != "filtered" && view != "both" {
		http.Error(w, "view is raw, filtered or both", http.StatusBadRequest)
		return
	}
	_, chosen, ok := s.source(q.Get("source"))
	if !ok || q.Get("source") == "" {
		http.NotFound(w, r)
		return
	}
	f, err := filterFrom(q, chosen.Filter)
	if err != nil {
		http.Error(w, "That is not a choice LiferCam knows.", http.StatusBadRequest)
		return
	}
	src, err := s.Sound.SoundWatch(r.Context(), chosen.Name)
	switch {
	case errors.Is(err, ErrManyListeners):
		http.Error(w, "Two are listening to this already. Close one and try again.", http.StatusTooManyRequests)
		return
	case errors.Is(err, ErrNoSource):
		http.NotFound(w, r)
		return
	case err != nil:
		http.Error(w, "LiferCam could not open this sound.", http.StatusServiceUnavailable)
		return
	}
	defer src.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Accel-Buffering", "no") // a proxy is not to hold it back
	w.WriteHeader(http.StatusOK)
	flush := http.NewResponseController(w)
	flush.Flush() //nolint:errcheck // the first sound may be a while
	chain := soundfilter.New(f)
	buf := make([]byte, 6400)
	var samples []float32
	var out []byte
	for {
		n, err := src.Read(buf)
		if n >= 2 {
			raw := buf[:n&^1]
			out = out[:0]
			filtered := raw
			if view != "raw" && chain != nil {
				samples = soundfilter.FromPCM16(samples[:0], raw)
				chain.Apply(samples)
				filtered = soundfilter.AppendPCM16(nil, samples)
			}
			switch view {
			case "raw":
				out = append(out, raw...)
			case "filtered":
				out = append(out, filtered...)
			default:
				for i := 0; i < len(raw); i += 2 {
					out = append(out, raw[i], raw[i+1], filtered[i], filtered[i+1])
				}
			}
			if _, err := w.Write(out); err != nil {
				return
			}
			if flush.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
