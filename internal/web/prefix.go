package web

// The page behind a path prefix. Home Assistant shows an app's page through
// "ingress": a proxy that serves it under a long path such as
// /api/hassio_ingress/<token>/, takes that part off each request before
// passing it on, and names it in a header.
//
// The design: everywhere inside the program an address is a path of LiferCam's
// own ("/visit?..."), and the prefix is put in front only where an address
// leaves the program: in a template, with the function "at", and in a
// redirect, with redirect. The scripts and the live playlists use only
// addresses the templates gave them, or ones relative to those. With no proxy
// the prefix is "" and every page is exactly as it was. (A <base> element with
// relative addresses would have changed every page and every "#" link.)
//
// The prefix header is read only on requests from the address the owner named
// as the proxy's (Server.ProxyFrom). So nothing a stranger sends from elsewhere
// is acted on.

import (
	"context"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

type rootKey struct{}

// rootOf is the prefix this request was served under, "" for none.
func rootOf(r *http.Request) string {
	root, _ := r.Context().Value(rootKey{}).(string)
	return root
}

// rootHeaders are where the proxy names the prefix. Home Assistant 2026.12
// sends both with the same value; X-Ingress-Path is to be removed in 2027.12.
// The LiferCam Proxy app passes them on unchanged.
var rootHeaders = []string{"X-Forwarded-Prefix", "X-Ingress-Path"}

// plainPath is all a prefix may be made of.
var plainPath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)

// prefixFrom reads the prefix from the proxy's header, "" when there is none
// or it is not a plain path.
func prefixFrom(h http.Header) string {
	for _, name := range rootHeaders {
		p := strings.TrimRight(h.Get(name), "/")
		if len(p) <= 200 && plainPath.MatchString(p) && !strings.Contains(p+"/", "/../") {
			return p
		}
	}
	return ""
}

// behindProxy treats requests from the trusted proxy's address apart: the
// proxy (Home Assistant, through the LiferCam Proxy app) has signed the person
// in, so the Host line is whatever it sends and is not checked, and the prefix
// it names is believed. Every other address gets direct, which reads no such
// header. proxy is asked on each request, so a new setting counts at once; the
// zero address is no proxy.
func behindProxy(proxy func() netip.Addr, pages, direct http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if trusted := proxy().Unmap(); trusted.IsValid() {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			from, err2 := netip.ParseAddr(host)
			if err == nil && err2 == nil && from.Unmap() == trusted {
				ctx := context.WithValue(r.Context(), rootKey{}, prefixFrom(r.Header))
				pages.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		direct.ServeHTTP(w, r)
	})
}

// proxied says whether the request came from the trusted proxy.
func proxied(r *http.Request) bool {
	_, ok := r.Context().Value(rootKey{}).(string)
	return ok
}

// forwardedHost is the name the browser used, as the proxy tells it: only a
// request from the trusted proxy is believed.
func forwardedHost(r *http.Request, origin *url.URL) bool {
	return proxied(r) && strings.EqualFold(origin.Host, r.Header.Get("X-Forwarded-Host"))
}

// under puts the prefix before a path of this page. Anything else (an empty
// address, another site's) is left as it is.
func under(root, address string) string {
	if root == "" || !strings.HasPrefix(address, "/") || strings.HasPrefix(address, "//") {
		return address
	}
	return root + address
}

// redirect sends the browser to a path of this page, under the prefix.
func redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, under(rootOf(r), safeNext(path)), http.StatusSeeOther)
}

// pageTmpl is a page's template, made ready once for each prefix it is asked
// for. There is one prefix for each proxy, so very few.
type pageTmpl struct {
	base   *template.Template // never executed, so that it can be copied
	mu     sync.Mutex
	rooted map[string]*template.Template
}

// atFunc is the "at" and "root" of the templates.
func atFunc(root string) template.FuncMap {
	return template.FuncMap{
		"at":   func(address string) string { return under(root, address) },
		"root": func() string { return root },
	}
}

// rootsKept bounds the copies, should a proxy ever send many prefixes.
const rootsKept = 8

func (p *pageTmpl) under(root string) (*template.Template, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.rooted[root]; t != nil {
		return t, nil
	}
	t, err := p.base.Clone()
	if err != nil {
		return nil, err
	}
	t.Funcs(atFunc(root))
	if p.rooted == nil || len(p.rooted) >= rootsKept {
		p.rooted = map[string]*template.Template{}
	}
	p.rooted[root] = t
	return t, nil
}
