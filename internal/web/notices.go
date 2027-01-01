package web

// The Open-source notices page: what LiferCam is made with, and the licence and
// notice texts, all from inside the program (package notices).

import (
	"html/template"
	"net/http"
	"strings"

	"lifercam/internal/notices"
)

var noticesTmpl = &pageTmpl{base: template.Must(template.New("notices").Funcs(atFunc("")).Funcs(template.FuncMap{"text": notices.Text, "label": textLabel}).Parse(deepLinkTmpl + head + `
<style>pre.licence { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12px; max-height: 60vh; overflow: auto; }
.part p { margin: 2px 0; overflow-wrap: anywhere; }</style>
<h1>Open-source notices</h1>
<h2>LiferCam itself</h2>
<section class="card part">
  <p>LiferCam is free software under the GNU Affero General Public License, version 3 ({{.OwnLicence}}). You may use, study, change and share it under that licence.</p>
  <p>Its source code: <a href="{{.SourceURL}}" rel="noreferrer noopener">{{.SourceURL}}</a></p>
  <p class="dim">If you change it and let other people use your copy through this page, offer them your changed source.</p>
  <details><summary class="linkish">Licence text</summary><pre class="licence">{{text .OwnText}}</pre></details>
</section>
<p>LiferCam is built with other people's work. This is each part, its licence and whom to credit.</p>
{{range .Groups}}<h2>{{.Title}}</h2>
<p class="dim">{{.About}}</p>
{{range .Parts}}<section class="card part">
  <p><b>{{.Name}}</b> <span class="dim">{{.Version}}</span></p>
  <p>{{.Use}}. Licence: {{.Licence}}</p>
  {{if .Credit}}<p>{{.Credit}}</p>{{end}}
  <p class="dim"><a href="{{.Source}}" rel="noreferrer noopener">{{.Source}}</a></p>
  {{range .Texts}}<details><summary class="linkish">{{label .}}</summary><pre class="licence">{{text .}}</pre></details>{{end}}
</section>{{end}}{{end}}
<p><a href="{{at "/settings"}}">Back to Settings</a></p>
` + foot))}

func (s *Server) notices(w http.ResponseWriter, r *http.Request) {
	pg, err := s.page(r, "Open-source notices · LiferCam", "settings")
	if err != nil {
		fail(w, err)
		return
	}
	render(w, r, noticesTmpl, struct {
		Page
		Groups                         []notices.Group
		OwnLicence, OwnText, SourceURL string
	}{pg, notices.Groups(), notices.OwnLicence, notices.OwnText, notices.SourceURL})
}

// textLabel is what the line that opens a text says.
func textLabel(name string) string {
	switch {
	case strings.Contains(name, "ThirdPartyNotices"):
		return "Its third-party notices"
	case strings.Contains(name, "NOTICE"):
		return "Notice"
	}
	return "Licence text"
}
