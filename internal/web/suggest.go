package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// The names offered while typing are served once, as a small script of their
// own that the browser keeps, and not inside every page. The name box is a
// plain text box without it, and any name in the name book can be typed
// whether or not it is offered.

// suggestions are the common names offered, sorted: those of the species
// Suggest gives, or every name when it gives none. It is empty when names
// cannot be typed at all.
func (s *Server) suggestions() []string {
	f, ok := s.Names.(finder)
	if !ok {
		return nil
	}
	if s.Suggest != nil {
		var out []string
		for _, id := range s.Suggest() {
			if n := s.Names.Common(id); n != "" {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			return sortedNames(out)
		}
	}
	return sortedNames(slices.Clone(f.CommonNames()))
}

// sortedNames keeps the list, and so its address, the same from call to call.
func sortedNames(l []string) []string {
	slices.Sort(l)
	return slices.Compact(l)
}

// namesScript fills the page's datalist. json.Marshal escapes everything that
// could end a string or a script.
func namesScript(list []string) (body []byte, version string) {
	raw, err := json.Marshal(list)
	if err != nil { // a list of strings always marshals
		raw = []byte("[]")
	}
	var b bytes.Buffer
	b.WriteString("(function(){var n=")
	b.Write(raw)
	b.WriteString(`,d=document.getElementById("names"),f=document.createDocumentFragment();if(!d)return;` +
		`for(var i=0;i<n.length;i++){var o=document.createElement("option");o.value=n[i];f.appendChild(o)}d.appendChild(f)})();`)
	sum := sha256.Sum256(b.Bytes())
	return b.Bytes(), hex.EncodeToString(sum[:8])
}

// namesURL is the address a page loads the names from, "" when there is no name
// box. It changes when the names do, so the browser may keep each one for long.
func (s *Server) namesURL() string {
	list := s.suggestions()
	if len(list) == 0 {
		return ""
	}
	_, v := namesScript(list)
	return "/names.js?v=" + v
}

func (s *Server) namesJS(w http.ResponseWriter, r *http.Request) {
	body, v := namesScript(s.suggestions())
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", `"`+v+`"`)
	if r.URL.Query().Get("v") == v {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache") // an old or bare address: ask again
	}
	http.ServeContent(w, r, "names.js", time.Time{}, bytes.NewReader(body))
}
