package web

import (
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
)

// The page has no sign-in: it is meant for the home network. That leaves one
// way in for a stranger's web page, DNS rebinding: a site whose name is made to
// point at this box's address, so the browser treats the box as that site and
// lets its scripts read and post here. Such a request always names the
// stranger's site in its Host line, so the page answers only when Host is
//
//   - an IP address (a name cannot be rebound to look like one),
//   - localhost,
//   - this computer's own name, with or without ".local", or
//   - a name the owner listed in the settings (`hosts`).
//
// Everything else gets 421 with a plain line saying what to add.

// allowedHosts is the set of names the page answers to, in lower case.
func allowedHosts(extra []string) map[string]bool {
	ok := map[string]bool{"localhost": true}
	add := func(h string) {
		h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
		if h != "" {
			ok[h] = true
		}
	}
	if h, err := os.Hostname(); err == nil {
		add(h)
		if !strings.Contains(h, ".") {
			add(h + ".local")
		}
	}
	for _, h := range extra {
		add(h)
	}
	return ok
}

// hostOf is the name part of a Host line, lower case, without port, brackets
// or a trailing dot; ok is false when the line is not a host at all.
func hostOf(hostport string) (host string, ok bool) {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || strings.ContainsAny(h, " /\\@?#") {
		return "", false
	}
	return h, true
}

// hostAllowed reports whether a request's Host names this box.
func hostAllowed(hostport string, names map[string]bool) bool {
	h, ok := hostOf(hostport)
	if !ok {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	return names[h] || strings.HasSuffix(h, ".localhost")
}

// onlyOwnHosts wraps the whole page with the Host check.
func onlyOwnHosts(names map[string]bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostAllowed(r.Host, names) {
			http.Error(w, "LiferCam does not answer to this name. Open it by the computer's address, or add the name to \"hosts\" in the settings.", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}
