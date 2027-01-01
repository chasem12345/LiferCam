package web

// The page while the model files are not there yet: it says what is being
// downloaded, or what is missing and what to do. The program swaps in the usual
// page once the files are in place.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/netip"
	"time"
)

// The states of the models while the page waits for them.
const (
	ModelsDownloading = "downloading"
	ModelsMissing     = "missing"
	ModelsLoading     = "loading"
)

// ModelsWait is how the wait for the model files stands.
type ModelsWait struct {
	State string `json:"state"`
	// Done and Total are the bytes of the download going on.
	Done  int64 `json:"downloadedBytes,omitempty"`
	Total int64 `json:"totalBytes,omitempty"`
	// Problem says what is missing and what to do about it.
	Problem string `json:"problem,omitempty"`
}

var waitingTmpl = template.Must(template.New("waiting").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="3">
<title>LiferCam</title><style>` + css + `
progress { width: 100%; height: 14px; accent-color: var(--accent); }</style></head><body>
<main style="max-width: 640px">
<h1>LiferCam</h1>
<section class="card" style="margin-top:14px">
{{if eq .State "downloading"}}<h2 style="margin-top:0">Downloading the model files</h2>
<progress max="100" value="{{.Percent}}">{{.Percent}}%</progress>
<p role="status">{{.Megabytes}} ({{.Percent}}%)</p>
<p class="dim">This happens once. LiferCam starts watching by itself when it is done.</p>
{{else if eq .State "missing"}}<h2 style="margin-top:0">LiferCam is not watching: model files are missing</h2>
<p class="problem" role="alert">{{.Problem}}</p>
{{else}}<h2 style="margin-top:0">Starting</h2><p role="status">Loading the models.</p>{{end}}
</section></main></body></html>
`))

// Waiting serves that page, and a /status.json that answers (so that the
// program is not taken for dead while it downloads). It answers to the same
// names as the usual page.
func Waiting(hosts []string, proxy func() netip.Addr, version string, started time.Time, now func() ModelsWait) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(struct { //nolint:errcheck // the reader went away
			Version string     `json:"version"`
			Started time.Time  `json:"started"`
			Models  ModelsWait `json:"models"`
		}{version, started, now()})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		v := struct {
			ModelsWait
			Percent   int64
			Megabytes string
		}{ModelsWait: now()}
		if v.Total > 0 {
			v.Percent = min(100, v.Done*100/v.Total)
			v.Megabytes = fmt.Sprintf("%d of %d MB", v.Done/1_000_000, (v.Total+500_000)/1_000_000)
		}
		var b bytes.Buffer
		if err := waitingTmpl.Execute(&b, v); err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		// A saved address of another page is not there yet.
		if r.URL.Path != "/" {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		w.Write(b.Bytes()) //nolint:errcheck // the reader went away
	})
	direct := onlyOwnHosts(allowedHosts(hosts), mux)
	return behindProxy(proxy, mux, direct)
}
