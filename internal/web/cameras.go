package web

// The camera buttons of the day page, shown when there is more than one camera.

import (
	"net/url"
	"slices"
	"time"

	"lifercam/internal/store"
)

type cameraLink struct {
	Text, Link string
	On         bool
}

// dayCameras is every camera to offer: those watched now, then any other that
// has a visit on the day, then the one asked for when it is neither.
func (s *Server) dayCameras(visits []store.EffVisit, asked string) []string {
	var out, more []string
	if s.Live != nil {
		for _, c := range s.Live.Cameras() {
			out = append(out, c.Name)
		}
	}
	for _, e := range visits {
		if !slices.Contains(out, e.Camera) && !slices.Contains(more, e.Camera) {
			more = append(more, e.Camera)
		}
	}
	slices.Sort(more)
	out = append(out, more...)
	// A made-up name must not bring the buttons to a box with one camera.
	if asked != "" && len(out) > 1 && !slices.Contains(out, asked) {
		out = append(out, asked)
	}
	return out
}

// cameraLinks keeps the day's other filters and Select mode. The day is named
// only when the page's address named it: "Here now" goes by that.
func cameraLinks(cameras []string, on string, day time.Time, asked bool, run string, q url.Values) []cameraLink {
	if len(cameras) < 2 {
		return nil
	}
	link := func(camera string) string {
		u := url.Values{}
		if asked {
			u.Set("day", day.Format(dayFormat))
		}
		if run != "" {
			u.Set("run", run)
		}
		for _, k := range []string{"species", "area", "select"} {
			if v := q.Get(k); v != "" {
				u.Set(k, v)
			}
		}
		if camera != "" {
			u.Set("camera", camera)
		}
		if len(u) == 0 {
			return "/"
		}
		return "/?" + u.Encode()
	}
	out := []cameraLink{{"All cameras", link(""), on == ""}}
	for _, c := range cameras {
		out = append(out, cameraLink{c, link(c), on == c})
	}
	return out
}

const camerasTmpl = `{{define "cameras"}}{{if .CameraLinks}}<nav class="sorts" aria-label="Cameras">{{range .CameraLinks}}<a class="btn{{if .On}} on{{end}}" href="{{at .Link}}"{{if .On}} aria-current="true"{{end}}>{{.Text}}</a>{{end}}</nav>{{end}}{{end}}`
