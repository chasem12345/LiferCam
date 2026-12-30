package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestThePageAnswersOnlyToItsOwnNames(t *testing.T) {
	names := allowedHosts([]string{"BirdBox.lan."})
	for host, want := range map[string]bool{
		"localhost":                 true,
		"localhost:8090":            true,
		"LOCALHOST:8090":            true,
		"127.0.0.1:8090":            true,
		"192.168.1.50":              true,
		"[::1]:8090":                true,
		"[fe80::1]":                 true,
		"birdbox.lan":               true,
		"birdbox.lan:8090":          true,
		"birdbox.lan.:8090":         true,
		"feeder.localhost":          true,
		"evil.example":              false,
		"evil.example:8090":         false,
		"192.168.1.50.evil.example": false,
		"localhost.evil.example":    false,
		"birdbox.lan.evil.example":  false,
		"":                          false,
		"a b":                       false,
		"user@localhost":            false,
	} {
		if got := hostAllowed(host, names); got != want {
			t.Errorf("%q: allowed %v, want %v", host, got, want)
		}
	}
}

// A page on another site whose name was pointed at this box (DNS rebinding)
// gets nothing, whatever it asks for; the same request by address is served.
func TestAStrangersNameGetsNothing(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("the page")) })
	h := onlyOwnHosts(allowedHosts(nil), inner)
	for _, c := range []struct {
		method, host string
		want         int
	}{
		{"GET", "evil.example", http.StatusMisdirectedRequest},
		{"POST", "evil.example:8090", http.StatusMisdirectedRequest},
		{"GET", "192.168.1.50:8090", http.StatusOK},
		{"POST", "localhost:8090", http.StatusOK},
	} {
		r := httptest.NewRequest(c.method, "/visit/mark", nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s as %s: %d, want %d", c.method, c.host, w.Code, c.want)
		}
		if c.want != http.StatusOK && w.Body.String() == "the page" {
			t.Errorf("%s as %s: the page was served", c.method, c.host)
		}
	}
}
