package web

// The clip on the visit page, and what the "Scrub / still" player (scrub.go)
// asks about a clip: the times of its frames and the name of a saved picture.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func clipFramesLink(run, id string) string {
	return "/visit/frames?" + url.Values{"run": {run}, "id": {id}}.Encode()
}

// stillName is the start of the name a picture saved from a visit's clip gets;
// the player adds how far into the clip it was.
func (s *Server) stillName(species string, notBird bool, start time.Time) string {
	name := "unnamed"
	switch {
	case notBird:
		name = "not-a-bird"
	case species != "":
		if w := fileWord(s.name(species)); w != "" {
			name = strings.ToLower(w)
		}
	}
	return name + "-" + start.In(s.loc()).Format("20060102-150405")
}

// clipFrames answers with the times of a visit's clip's frames in seconds, an
// empty list when they cannot be told (the player then steps by 1/25 s).
func (s *Server) clipFrames(w http.ResponseWriter, r *http.Request) {
	row, _, ok, err := s.Store.Visit(r.URL.Query().Get("run"), r.URL.Query().Get("id"))
	if err != nil {
		fail(w, err)
		return
	}
	if !ok || row.ClipFile == "" {
		http.NotFound(w, r)
		return
	}
	times := []float64{}
	if f, err := s.openClip(row.ClipFile); err == nil {
		defer f.Close()
		if st, err := f.Stat(); err == nil {
			for _, t := range mp4FrameTimes(f, st.Size()) {
				// Five places are a hundredth of a millisecond.
				n, _ := strconv.ParseFloat(strconv.FormatFloat(t, 'f', 5, 64), 64)
				times = append(times, n)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(times) //nolint:errcheck // the browser has gone
}

// openClip opens a visit's clip wherever it is.
func (s *Server) openClip(rel string) (*os.File, error) {
	where, ok, err := s.Store.ClipPlace(rel)
	if err != nil {
		return nil, err
	}
	if ok && where != "" {
		return s.Store.OpenAwayClip(where, rel)
	}
	root, err := os.OpenRoot(s.Store.MediaDir())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(rel))
}

// clipTmpl is the clip on the visit page. The video's own controls and the
// link that saves the clip work without script; "Scrub / still" (scrub.go)
// shows only with it.
var clipTmpl = `{{define "clip"}}<video id="clip" class="hero" controls preload="none" playsinline{{if .Big}} poster="{{at .Big}}"{{end}} src="{{at .Clip}}"></video>
<p id="clipfail" class="problem" role="alert" hidden>This browser cannot play the camera's video. Save the clip and open it in another player.</p>
<p class="btns"><button type="button" class="primary scrub-open" data-clip="{{at .Clip}}" data-frames="{{at .Frames}}" data-name="{{.Still}}" data-title="{{.V.Name}}" hidden>Scrub / still</button>
<a class="btn" href="{{at .Clip}}" download>Save the clip</a></p>
<script>
(function(){
var v=document.getElementById("clip"),m=document.getElementById("clipfail");
function no(){m.hidden=false}
v.addEventListener("error",no);
v.addEventListener("loadedmetadata",function(){if(!v.videoWidth)no()});
})();
</script>
` + scrubTag + `{{end}}`
