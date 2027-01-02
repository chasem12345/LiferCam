package web

// The LiferCam bird (the same picture as the LiferCam Proxy app's icon), served
// from the program itself for the top bar and the browser tab, and the small
// drawings of the sections along the bottom of a phone.

import (
	_ "embed"
	"net/http"
)

//go:embed mark.png
var markPNG []byte

func (s *Server) markFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(markPNG) //nolint:errcheck // the reader went away
}

// The sections' drawings, 24 by 24, in the colour of the text around them.
const (
	iconOpen  = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">`
	iconToday = iconOpen + `<circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M4.6 4.6l1.4 1.4M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4L6 18M18 6l1.4-1.4"/></svg>`
	iconLive  = iconOpen + `<rect x="2.5" y="6" width="13" height="12" rx="2.5"/><path d="M15.5 10.5l6-3.5v10l-6-3.5z"/></svg>`
	iconCheck = iconOpen + `<circle cx="12" cy="12" r="9"/><path d="M8 12.4l2.8 2.8L16.2 9.8"/></svg>`
	iconList  = iconOpen + `<rect x="3.5" y="3.5" width="7" height="7" rx="1.5"/><rect x="13.5" y="3.5" width="7" height="7" rx="1.5"/><rect x="3.5" y="13.5" width="7" height="7" rx="1.5"/><rect x="13.5" y="13.5" width="7" height="7" rx="1.5"/></svg>`
	iconSum   = iconOpen + `<path d="M3 20.5h18M6 17V11M12 17V5M18 17v-4"/></svg>`
	iconSet   = iconOpen + `<path d="M3 7h10M17 7h4M3 17h4M11 17h10"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></svg>`
)
