package about

// A fake server stands in for Wikipedia, iNaturalist and the photo store. No
// test asks the real sites anything.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	bird = "avibase-4E74AE22"
	sci  = "Cardinalis cardinalis"
	com  = "Northern Cardinal"
)

var start = time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *clock) sleep(_ context.Context, d time.Duration) error { c.add(d); return nil }

type seen struct {
	host, path, agent, ifNoneMatch, encoding, cookie, referer string
	at                                                        time.Time
}

type fakePhoto struct {
	id          int64
	license     string // "" is all rights reserved
	attribution string
	medium      string // "" for the usual address
}

type sites struct {
	mu          sync.Mutex
	clock       *clock
	requests    []seen
	inHand, max int

	summary  map[string]string // title -> extract
	extracts map[string]string // title -> the whole article as plain text
	titles   map[string]string // asked title -> the article's own, the common name when not given
	etag     string
	taxa     []map[string]any
	photos   []fakePhoto
	status   map[string]int // host -> a status every request gets
	retry    string
	big      string // a path part whose answer is huge
	fails    string // a path part that is answered with a server's error

	observations []fakeObservation
	rawObs       []byte // said as it is, in place of observations
}

func (s *sites) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.inHand++
	s.max = max(s.max, s.inHand)
	s.requests = append(s.requests, seen{r.Host, r.URL.RequestURI(), r.UserAgent(), r.Header.Get("If-None-Match"),
		r.Header.Get("Accept-Encoding"), r.Header.Get("Cookie"), r.Header.Get("Referer"), s.clock.now()})
	status, big := s.status[r.Host], s.big != "" && strings.Contains(r.URL.Path, s.big)
	if s.fails != "" && strings.Contains(r.URL.Path, s.fails) {
		status = http.StatusInternalServerError
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inHand--
		s.mu.Unlock()
	}()
	if status != 0 {
		if s.retry != "" {
			w.Header().Set("Retry-After", s.retry)
		}
		w.WriteHeader(status)
		return
	}
	if big {
		w.Write(bytes.Repeat([]byte(" "), 5<<20)) //nolint:errcheck
		return
	}
	switch {
	case r.Host == wikipediaHost && r.URL.Path == "/w/api.php":
		q := r.URL.Query()
		json.NewEncoder(w).Encode(map[string]any{"batchcomplete": true, "query": map[string]any{"pages": []any{ //nolint:errcheck
			map[string]any{"title": q.Get("titles"), "extract": s.extracts[q.Get("titles")]}}}})
	case r.Host == wikipediaHost:
		title := strings.ReplaceAll(strings.TrimPrefix(r.URL.Path, "/api/rest_v1/page/summary/"), "_", " ")
		text, ok := s.summary[title]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
			if r.Header.Get("If-None-Match") == s.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"type": "standard", "title": cmp.Or(s.titles[title], com), "extract": text, "revision": "123", //nolint:errcheck
			"timestamp":    "2026-12-01T00:00:00Z",
			"content_urls": map[string]any{"desktop": map[string]any{"page": "https://en.wikipedia.org/wiki/Northern_cardinal"}}})
	case r.Host == inatAPIHost && r.URL.Path == "/v1/taxa":
		json.NewEncoder(w).Encode(map[string]any{"results": s.taxa}) //nolint:errcheck
	case r.Host == inatAPIHost && r.URL.Path == "/v1/observations":
		if s.rawObs != nil {
			w.Write(s.rawObs) //nolint:errcheck
			return
		}
		var found []any
		for _, o := range s.observations {
			found = append(found, o.answer())
		}
		json.NewEncoder(w).Encode(map[string]any{"results": found}) //nolint:errcheck
	case r.Host == inatAPIHost:
		var photos []map[string]any
		for _, p := range s.photos {
			m := map[string]any{"id": p.id, "attribution": p.attribution, "medium_url": p.medium, "license_code": p.license}
			if p.license == "" {
				m["license_code"] = nil
			}
			if p.medium == "" {
				m["medium_url"] = "https://" + inatOpenHost + "/photos/" + strconv.FormatInt(p.id, 10) + "/medium.jpg"
			}
			photos = append(photos, map[string]any{"photo": m})
		}
		t := map[string]any{}
		for _, x := range s.taxa {
			if x["name"] == sci && x["rank"] == "species" {
				for k, v := range x {
					t[k] = v
				}
			}
		}
		t["taxon_photos"] = photos
		json.NewEncoder(w).Encode(map[string]any{"results": []any{t}}) //nolint:errcheck
	default:
		jpeg.Encode(w, image.NewRGBA(image.Rect(0, 0, 20, 10)), nil) //nolint:errcheck
	}
}

// toFake sends every request to the fake server, keeping the host it was for.
type toFake struct{ to *url.URL }

func (t toFake) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Host = r.URL.Host
	c.URL.Scheme, c.URL.Host = t.to.Scheme, t.to.Host
	// As the real transport does when the caller sets none.
	return http.DefaultTransport.RoundTrip(c)
}

func taxonOf(name, rank string) map[string]any {
	return map[string]any{"id": 9083, "name": name, "rank": rank, "iconic_taxon_name": "Aves", "is_active": true}
}

func ok(n int64, license string) fakePhoto {
	return fakePhoto{id: n, license: license, attribution: "(c) Someone " + strconv.FormatInt(n, 10) + ", some rights reserved"}
}

type rig struct {
	t         *testing.T
	sites     *sites
	clock     *clock
	dir       string
	transport http.RoundTripper
	lib       *Library
}

func newRig(t *testing.T) *rig {
	t.Helper()
	c := &clock{t: start}
	s := &sites{clock: c, status: map[string]int{},
		summary: map[string]string{sci: "The northern cardinal (Cardinalis cardinalis) is a bird."},
		taxa:    []map[string]any{taxonOf(sci, "species")},
		photos:  []fakePhoto{ok(1, "cc-by")}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	r := &rig{t: t, sites: s, clock: c, dir: filepath.Join(t.TempDir(), "about"), transport: toFake{u}}
	r.lib = r.library(true, false)
	return r
}

func (r *rig) library(on, never bool) *Library {
	l := New(Options{Dir: r.dir, Version: "9", On: on, Never: never, Transport: r.transport, Now: r.clock.now, Sleep: r.clock.sleep,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	r.t.Cleanup(l.Close)
	return l
}

func (r *rig) wait() {
	r.t.Helper()
	for range 1000 {
		r.lib.mu.Lock()
		n := len(r.lib.waiting)
		r.lib.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatal("the fetch did not end")
}

func (r *rig) fetch() Entry {
	r.t.Helper()
	r.lib.Want(bird, sci, com)
	r.wait()
	e, _ := r.lib.Get(bird)
	return e
}

func (r *rig) count() int {
	r.sites.mu.Lock()
	defer r.sites.mu.Unlock()
	return len(r.sites.requests)
}

func TestASpeciesIsFetchedOnceAndKeptOnDisk(t *testing.T) {
	r := newRig(t)
	e := r.fetch()
	if e.Wikipedia.Text == "" || e.Wikipedia.URL != "https://en.wikipedia.org/wiki/Northern_cardinal" || e.Wikipedia.Revision != "123" ||
		e.Wikipedia.License != "CC BY-SA 4.0" || !e.Wikipedia.Checked.Equal(r.clock.now().Add(-r.clock.now().Sub(e.Wikipedia.Checked))) {
		t.Fatalf("article: %+v", e.Wikipedia)
	}
	if len(e.INat.Photos) != 1 || e.INat.Photos[0].Attribution != "(c) Someone 1, some rights reserved" ||
		e.INat.Photos[0].PageURL != "https://www.inaturalist.org/photos/1" {
		t.Fatalf("photos: %+v", e.INat)
	}
	data, kind, got := r.lib.PhotoData(bird, 1)
	if !got || kind != "image/jpeg" || len(data) == 0 {
		t.Fatal("the photo is not on disk")
	}
	if _, err := os.Stat(filepath.Join(r.dir, bird, "about.json")); err != nil {
		t.Fatal(err)
	}
	for _, q := range r.sites.requests {
		if q.agent != "LiferCam/9 (bird feeder camera program; species pages; lifercam@lifer-list.com)" || q.cookie != "" || q.referer != "" || q.encoding != "gzip" {
			t.Errorf("%s%s was asked as %+v", q.host, q.path, q)
		}
	}
	n := r.count()
	if r.lib.Want(bird, sci, com) || r.count() != n {
		t.Error("asked again at once")
	}
}

func TestOnlyPhotosThatMayBeSoldAndResizedAreKept(t *testing.T) {
	r := newRig(t)
	r.sites.photos = []fakePhoto{ok(1, "cc-by-nc"), ok(2, "cc-by-nd"), ok(3, "cc-by-nc-sa"), ok(4, "cc-by-nc-nd"), ok(5, ""),
		ok(6, "gfdl"), ok(7, "CC-BY-SOMETHING"), ok(8, "cc0"), ok(9, "cc-by"), ok(10, "cc-by-sa"), ok(11, "cc-by")}
	e := r.fetch()
	var got []int64
	for _, p := range e.INat.Photos {
		got = append(got, p.ID)
	}
	if len(got) != 3 || got[0] != 8 || got[1] != 9 || got[2] != 10 {
		t.Fatalf("kept %v", got)
	}
	for why, n := range map[string]int{"cc-by-nc": 1, "cc-by-nd": 1, "cc-by-nc-sa": 1, "cc-by-nc-nd": 1, "all rights reserved": 1, "gfdl": 1, "CC-BY-SOMETHING": 1} {
		if e.INat.Refused[why] != n {
			t.Errorf("refused[%s] = %d in %v", why, e.INat.Refused[why], e.INat.Refused)
		}
	}
	for _, q := range r.sites.requests {
		if q.host == inatOpenHost && !strings.Contains(q.path, "/photos/8/") && !strings.Contains(q.path, "/photos/9/") && !strings.Contains(q.path, "/photos/10/") {
			t.Errorf("a refused photo was downloaded: %s", q.path)
		}
	}
}

func TestAPhotoFromElsewhereIsNotFetched(t *testing.T) {
	r := newRig(t)
	bad := ok(1, "cc0")
	bad.medium = "https://example.com/x.jpg"
	plain := ok(2, "cc0")
	plain.medium = "http://" + inatOpenHost + "/photos/2/medium.jpg"
	r.sites.photos = []fakePhoto{bad, plain}
	e := r.fetch()
	if len(e.INat.Photos) != 0 || e.INat.Problem == "" {
		t.Fatalf("%+v", e.INat)
	}
	for _, q := range r.sites.requests {
		if q.host == "example.com" || q.host == inatOpenHost {
			t.Errorf("fetched %s%s", q.host, q.path)
		}
	}
}

func TestOnlyASpeciesOfExactlyThisNameIsTaken(t *testing.T) {
	plant := taxonOf(sci, "species")
	plant["iconic_taxon_name"] = "Plantae"
	for name, taxa := range map[string][]map[string]any{
		"a near name":  {taxonOf("Cardinalis sinuatus", "species")},
		"a subspecies": {taxonOf(sci, "subspecies")},
		"a plant":      {plant},
		"nothing":      {},
	} {
		r := newRig(t)
		r.sites.taxa = taxa
		e := r.fetch()
		if len(e.INat.Photos) != 0 || e.INat.Problem != noTaxon {
			t.Errorf("%s: %+v", name, e.INat)
		}
		for _, q := range r.sites.requests {
			if q.host == inatAPIHost && strings.HasPrefix(q.path, "/v1/taxa/") {
				t.Errorf("%s: the taxon was read", name)
			}
		}
	}
}

func TestTheCommonNameIsTriedWhenTheScientificOneGivesNothing(t *testing.T) {
	r := newRig(t)
	r.sites.summary = map[string]string{com: "The northern cardinal is a bird."}
	if e := r.fetch(); e.Wikipedia.Text == "" {
		t.Fatalf("%+v", e.Wikipedia)
	}
}

func TestAnArticleAboutSomethingElseIsNotTaken(t *testing.T) {
	r := newRig(t)
	r.sites.summary = map[string]string{sci: "Cardinalis is a genus of birds.", com: "A cardinal is a church official."}
	r.sites.titles = map[string]string{sci: "Cardinalis", com: "Cardinal"}
	if e := r.fetch(); e.Wikipedia.Text != "" || e.Wikipedia.Problem != noArticle {
		t.Fatalf("%+v", e.Wikipedia)
	}
}

func TestHostileMarkupInAnExtractIsKeptAsPlainText(t *testing.T) {
	r := newRig(t)
	r.sites.summary[sci] = "<p>The <b>northern cardinal</b><script>alert(1)</script> &amp; <img src=x onerror=alert(2)> friends<style>p{}</style>\u202e.</p><iframe"
	e := r.fetch()
	if e.Wikipedia.Text != "The northern cardinal & friends ." {
		t.Errorf("%q", e.Wikipedia.Text)
	}
}

func TestALongExtractIsCutAndSaidSo(t *testing.T) {
	r := newRig(t)
	r.sites.summary[sci] = "Northern cardinal " + strings.Repeat("word ", 2000)
	e := r.fetch()
	if !e.Wikipedia.Shortened || len([]rune(e.Wikipedia.Text)) > maxText+4 {
		t.Errorf("%v %d", e.Wikipedia.Shortened, len(e.Wikipedia.Text))
	}
}

func TestAnswersOverTheSizeCapsAreRefused(t *testing.T) {
	r := newRig(t)
	r.sites.big = "summary"
	e := r.fetch()
	if e.Wikipedia.Text != "" || !strings.Contains(e.Wikipedia.Problem, "too large") || e.Wikipedia.Failed.IsZero() {
		t.Errorf("%+v", e.Wikipedia)
	}
	r = newRig(t)
	r.sites.big = "medium.jpg"
	e = r.fetch()
	if len(e.INat.Photos) != 0 || !strings.Contains(e.INat.Problem, "too large") {
		t.Errorf("%+v", e.INat)
	}
	if files, _ := filepath.Glob(filepath.Join(r.dir, bird, "photo-*")); len(files) != 0 {
		t.Errorf("kept %v", files)
	}
}

func TestRequestsGoOneAtATimeAndSpacedApart(t *testing.T) {
	r := newRig(t)
	for i := range 4 {
		r.lib.Want("avibase-0000000"+strconv.Itoa(i), sci, com)
	}
	r.wait()
	if r.sites.max != 1 {
		t.Errorf("%d requests at once", r.sites.max)
	}
	var last, wiki time.Time
	for i, q := range r.sites.requests {
		if i > 0 && q.at.Sub(last) < time.Second {
			t.Errorf("request %d came %s after the one before", i, q.at.Sub(last))
		}
		last = q.at
		if q.host == wikipediaHost {
			if !wiki.IsZero() && q.at.Sub(wiki) < wikipediaSpacing {
				t.Errorf("Wikipedia was asked again after %s", q.at.Sub(wiki))
			}
			wiki = q.at
		}
	}
	if len(r.sites.requests) < 12 {
		t.Errorf("only %d requests", len(r.sites.requests))
	}
}

func TestAFailureIsRememberedForADay(t *testing.T) {
	r := newRig(t)
	r.sites.status[wikipediaHost], r.sites.status[inatAPIHost] = 500, 500
	e := r.fetch()
	if e.Wikipedia.Failed.IsZero() || e.INat.Failed.IsZero() {
		t.Fatalf("%+v", e)
	}
	n := r.count()
	if n != 2 {
		t.Errorf("%d requests: a failure was tried again", n)
	}
	r.clock.add(23 * time.Hour)
	r.fetch()
	if r.count() != n {
		t.Error("asked again within a day")
	}
	r.clock.add(2 * time.Hour)
	delete(r.sites.status, wikipediaHost)
	delete(r.sites.status, inatAPIHost)
	if e = r.fetch(); e.Wikipedia.Text == "" || len(e.INat.Photos) != 1 || !e.Wikipedia.Failed.IsZero() {
		t.Errorf("%+v", e)
	}
}

func TestASiteThatIsBusyIsLeftAlone(t *testing.T) {
	r := newRig(t)
	r.sites.status[wikipediaHost], r.sites.retry = 429, "600"
	r.fetch()
	n := r.count()
	r.lib.Want("avibase-00000001", sci, com)
	r.wait()
	for _, q := range r.sites.requests[n:] {
		if q.host == wikipediaHost {
			t.Error("asked a busy site again")
		}
	}
	if e, _ := r.lib.Get("avibase-00000001"); !e.Wikipedia.Failed.IsZero() {
		t.Error("a request never made was noted as a failure")
	}
}

func TestAfterNinetyDaysItIsAskedAgainPolitely(t *testing.T) {
	r := newRig(t)
	r.sites.etag = `W/"1/a"`
	first := r.fetch()
	n := r.count()
	r.clock.add(89 * 24 * time.Hour)
	r.fetch()
	if r.count() != n {
		t.Fatal("asked again before 90 days")
	}
	r.clock.add(2 * 24 * time.Hour)
	r.sites.photos = []fakePhoto{ok(2, "cc0")}
	e := r.fetch()
	if r.sites.requests[n].ifNoneMatch != `W/"1/a"` {
		t.Errorf("no conditional request: %+v", r.sites.requests[n])
	}
	if e.Wikipedia.Text != first.Wikipedia.Text || !e.Wikipedia.Checked.After(first.Wikipedia.Checked) {
		t.Errorf("%+v", e.Wikipedia)
	}
	files, _ := filepath.Glob(filepath.Join(r.dir, bird, "photo-*"))
	if len(files) != 1 || filepath.Base(files[0]) != "photo-2.jpg" {
		t.Errorf("files: %v", files)
	}
	// A later failure keeps what was held.
	r.clock.add(91 * 24 * time.Hour)
	r.sites.status[wikipediaHost], r.sites.status[inatAPIHost] = 500, 500
	if e = r.fetch(); e.Wikipedia.Text == "" || len(e.INat.Photos) != 1 {
		t.Errorf("lost: %+v", e)
	}
}

func TestNothingIsAskedWhenOffOrInAReplay(t *testing.T) {
	r := newRig(t)
	for _, l := range []*Library{r.library(false, false), r.library(true, true)} {
		if l.Want(bird, sci, com) {
			t.Error("wanted")
		}
	}
	r.lib.SetOn(false)
	r.fetch()
	if r.count() != 0 {
		t.Fatalf("%d requests", r.count())
	}
	never := r.library(true, true)
	never.SetOn(true)
	if never.Want(bird, sci, com) || r.count() != 0 {
		t.Error("turning the setting on made a replay ask")
	}
}

func TestIdsAndFileNamesCannotLeaveTheFolder(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`} {
		if r.lib.Want(id, sci, com) {
			t.Errorf("%q was wanted", id)
		}
		if _, got := r.lib.Get(id); got {
			t.Errorf("%q was read", id)
		}
	}
	r.fetch()
	// A file edited by hand cannot reach outside, or bring in another licence
	// or address.
	path := filepath.Join(r.dir, bird, "about.json")
	raw, _ := os.ReadFile(path)
	var e Entry
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	good := e.INat.Photos[0]
	outside, nc, link := good, good, good
	outside.ID, outside.File = 2, "../../secret.jpg"
	nc.ID, nc.License = 3, "cc-by-nc"
	link.ID, link.PageURL = 4, "javascript:alert(1)"
	e.INat.Photos = []Photo{outside, nc, link}
	e.Wikipedia.URL = "https://en.wikipedia.org.example.com/x"
	raw, _ = json.Marshal(e)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ := r.lib.Get(bird)
	if len(got.INat.Photos) != 0 || got.Wikipedia.URL != "" || got.Wikipedia.Text != "" {
		t.Errorf("%+v", got)
	}
}

func TestThePackedTableSaysDietHabitatAndMigration(t *testing.T) {
	got := Traits(bird)
	// It stays all year, which is not said (see Traits).
	if len(got) != 2 || !strings.HasPrefix(got[0], "Eats ") || !strings.HasPrefix(got[1], "Lives ") {
		t.Errorf("Northern Cardinal: %q", got)
	}
	// Moved to another genus since AVONET: Cooper's Hawk.
	if got := Traits("avibase-EB98812F"); len(got) != 3 || got[2] != "Migrates" {
		t.Errorf("Cooper's Hawk: %q", got)
	}
	if got := Traits("avibase-nobody"); got != nil {
		t.Errorf("%q", got)
	}
	for id, codes := range table() {
		for i, list := range [][]Trait{Diets, Habitats, Migrations} {
			if codes[i] != '-' && words(list, codes[i]) == "" {
				t.Fatalf("%s has an unknown letter in %q", id, codes)
			}
		}
	}
	if n := len(table()); n < 10000 {
		t.Errorf("only %d species", n)
	}
}

type fakeObservation struct {
	observer, taxon  int64 // taxon 0 is the species itself
	grade            string
	captive, flagged bool
	marks            [][2]int // annotations: term, value
	photos           []fakePhoto
}

func (o fakeObservation) answer() map[string]any {
	var photos []map[string]any
	for _, p := range o.photos {
		m := map[string]any{"id": p.id, "attribution": p.attribution, "license_code": p.license, "url": p.medium, "flags": []any{}}
		if p.license == "" {
			m["license_code"] = nil
		}
		if p.medium == "" {
			m["url"] = "https://" + inatOpenHost + "/photos/" + strconv.FormatInt(p.id, 10) + "/square.jpg"
		}
		photos = append(photos, m)
	}
	flags := []any{}
	if o.flagged {
		flags = append(flags, map[string]any{"flag": "spam"})
	}
	var marks []map[string]any
	for _, m := range o.marks {
		marks = append(marks, map[string]any{"controlled_attribute_id": m[0], "controlled_value_id": m[1], "vote_score": 0})
	}
	return map[string]any{"quality_grade": cmp.Or(o.grade, "research"), "captive": o.captive, "flags": flags, "license_code": "cc-by-nc",
		"user":   map[string]any{"id": o.observer},
		"taxon":  map[string]any{"id": cmp.Or(o.taxon, 9083), "ancestor_ids": []int64{3, cmp.Or(o.taxon, 9083)}},
		"photos": photos, "annotations": marks}
}

func seenBy(observer int64, photos ...fakePhoto) fakeObservation {
	return fakeObservation{observer: observer, photos: photos}
}

func kept(e Entry) []int64 {
	var ids []int64
	for _, p := range e.INat.Photos {
		ids = append(ids, p.ID)
	}
	return ids
}

// asked is the requests whose path starts so.
func (r *rig) asked(prefix string) []seen {
	r.sites.mu.Lock()
	defer r.sites.mu.Unlock()
	var out []seen
	for _, q := range r.sites.requests {
		if strings.HasPrefix(q.path, prefix) {
			out = append(out, q)
		}
	}
	return out
}

func TestTooFewOfTheSpeciesPhotosAreFilledFromObservations(t *testing.T) {
	r := newRig(t)
	r.sites.photos = []fakePhoto{ok(1, "cc-by-nc"), ok(2, "")}
	r.sites.observations = []fakeObservation{
		seenBy(10, ok(20, "cc-by-nc"), ok(21, "cc-by"), ok(22, "cc0")),
		seenBy(11, ok(30, "cc0")),
		seenBy(12, ok(40, "cc-by-sa")),
		seenBy(13, ok(50, "cc-by")),
	}
	e := r.fetch()
	if got := kept(e); !slices.Equal(got, []int64{21, 30, 40}) {
		t.Fatalf("kept %v", got)
	}
	p := e.INat.Photos[0]
	if p.License != "cc-by" || p.Attribution != "(c) Someone 21, some rights reserved" || p.PageURL != "https://www.inaturalist.org/photos/21" ||
		p.FileURL != "https://"+inatOpenHost+"/photos/21/medium.jpg" {
		t.Errorf("%+v", p)
	}
	q := r.asked("/v1/observations?")
	if len(q) != 1 {
		t.Fatalf("asked %d times", len(q))
	}
	u, _ := url.Parse(q[0].path)
	for name, want := range map[string]string{"taxon_id": "9083", "photo_license": "cc0,cc-by,cc-by-sa", "quality_grade": "research",
		"captive": "false", "photos": "true", "order_by": "votes"} {
		if got := u.Query().Get(name); got != want {
			t.Errorf("%s = %q", name, got)
		}
	}
	if _, _, got := r.lib.PhotoData(bird, 40); !got {
		t.Error("the photo is not on disk")
	}
}

func TestEnoughOfTheSpeciesPhotosMeanNoObservationsAreAsked(t *testing.T) {
	r := newRig(t)
	r.sites.photos = []fakePhoto{ok(1, "cc0"), ok(2, "cc0"), ok(3, "cc0")}
	r.fetch()
	if len(r.asked("/v1/observations")) != 0 {
		t.Error("asked")
	}
}

func TestOneObserverGivesOnePhotoAndNoneTwice(t *testing.T) {
	r := newRig(t)
	own := ok(1, "cc-by")
	own.attribution = "(c) Jo, some rights reserved (CC BY)"
	r.sites.photos = []fakePhoto{own}
	sameName := ok(60, "cc-by-sa")
	sameName.attribution = "(c) Jo, some rights reserved (CC BY-SA)"
	nobody := func(n int64) fakePhoto { p := ok(n, "cc0"); p.attribution = "no rights reserved"; return p }
	r.sites.observations = []fakeObservation{
		seenBy(10, ok(1, "cc-by"), ok(5, "cc0")), // the observation the species' own photo is from
		seenBy(11, sameName),
		seenBy(12, nobody(70)),
		seenBy(12, nobody(71)),
		seenBy(13, nobody(80)),
	}
	if got := kept(r.fetch()); !slices.Equal(got, []int64{1, 70, 80}) {
		t.Fatalf("kept %v", got)
	}
}

func TestObservationsThatShouldNotBeUsedArePassedOver(t *testing.T) {
	r := newRig(t)
	r.sites.photos = nil
	casual, captive, other, flagged := seenBy(1, ok(1, "cc0")), seenBy(2, ok(2, "cc0")), seenBy(3, ok(3, "cc0")), seenBy(4, ok(4, "cc0"))
	casual.grade, captive.captive, other.taxon, flagged.flagged = "needs_id", true, 555, true
	dead, nest := seenBy(8, ok(10, "cc0")), seenBy(9, ok(11, "cc0"))
	dead.marks, nest.marks = [][2]int{{17, 19}}, [][2]int{{22, 24}, {22, 35}}
	elsewhere, unsized := ok(5, "cc0"), ok(6, "cc0")
	elsewhere.medium = "https://example.com/photos/5/square.jpg"
	unsized.medium = "https://" + inatOpenHost + "/photos/6/original.jpg"
	r.sites.observations = []fakeObservation{casual, captive, other, flagged, seenBy(5, elsewhere), seenBy(6, unsized),
		seenBy(7, ok(7, "cc-by-nc"), ok(8, "cc-by-nd"), ok(9, "")), dead, nest}
	e := r.fetch()
	if len(e.INat.Photos) != 0 || e.INat.Problem != noPhotos || e.INat.Refused["flagged"] != 1 {
		t.Fatalf("%+v", e.INat)
	}
	if n := len(r.asked("/photos/")); n != 0 {
		t.Errorf("%d files fetched", n)
	}
}

func TestPhotosInTheOpenDataStoreGoFirst(t *testing.T) {
	r := newRig(t)
	r.sites.photos = nil
	static := ok(1, "cc0")
	static.medium = "https://" + inatStaticHost + "/photos/1/square.jpg"
	r.sites.observations = []fakeObservation{seenBy(1, static), seenBy(2, ok(2, "cc0")), seenBy(3, ok(3, "cc0")), seenBy(4, ok(4, "cc0"))}
	if got := kept(r.fetch()); !slices.Equal(got, []int64{2, 3, 4}) {
		t.Fatalf("kept %v", got)
	}
}

func TestBrokenFilesDoNotHaveEveryObservationFetched(t *testing.T) {
	r := newRig(t)
	r.sites.big = "medium.jpg"
	for i := range int64(8) {
		r.sites.observations = append(r.sites.observations, seenBy(10+i, ok(10+i, "cc0")))
	}
	r.fetch()
	if n := len(r.asked("/photos/")); n != maxTries {
		t.Errorf("%d files asked for, the species' own included", n)
	}
}

func TestARealAnswerAboutObservationsIsRead(t *testing.T) {
	r := newRig(t)
	raw, err := os.ReadFile("testdata/observations.json")
	if err != nil {
		t.Fatal(err)
	}
	r.sites.rawObs, r.sites.photos = raw, nil
	r.sites.taxa[0]["id"] = 7513 // Carolina Wren, whose answer it is
	e := r.fetch()
	// The first is marked as a nest and passed over. The last is CC BY-NC; its
	// photo is CC BY, which counts.
	if got := kept(e); !slices.Equal(got, []int64{95382849, 451942870, 30601732}) {
		t.Fatalf("kept %v", got)
	}
	if p := e.INat.Photos[0]; p.License != "cc0" || p.Attribution != "no rights reserved" ||
		p.FileURL != "https://inaturalist-open-data.s3.amazonaws.com/photos/95382849/medium.jpeg" {
		t.Errorf("%+v", p)
	}
}

func TestWhenObservationsCannotBeAskedTheSpeciesPhotosAreKeptAndTheRestAskedTomorrow(t *testing.T) {
	r := newRig(t)
	r.sites.fails = "observations"
	r.sites.observations = []fakeObservation{seenBy(10, ok(20, "cc0"))}
	e := r.fetch()
	if got := kept(e); !slices.Equal(got, []int64{1}) || e.INat.Failed.IsZero() {
		t.Fatalf("%v %+v", got, e.INat)
	}
	n := r.count()
	r.clock.add(23 * time.Hour)
	r.fetch()
	if r.count() != n {
		t.Error("asked again within a day")
	}
	r.clock.add(2 * time.Hour)
	r.sites.fails = ""
	if got := kept(r.fetch()); !slices.Equal(got, []int64{1, 20}) {
		t.Fatalf("kept %v", got)
	}
	// A later refresh that fails half way keeps what was held, and leaves no
	// file behind that nothing names.
	r.clock.add(91 * 24 * time.Hour)
	r.sites.fails, r.sites.photos = "observations", []fakePhoto{ok(2, "cc0")}
	if got := kept(r.fetch()); !slices.Equal(got, []int64{1, 20}) {
		t.Errorf("kept %v", got)
	}
	files, _ := filepath.Glob(filepath.Join(r.dir, bird, "photo-*"))
	if len(files) != 2 {
		t.Errorf("files: %v", files)
	}
}

func TestWhatWasFetchedBeforeObservationsWereLookedAtIsFilledOnce(t *testing.T) {
	for held, due := range map[int]bool{0: true, 2: true, 3: false} {
		r := newRig(t)
		r.sites.photos = nil
		for i := range int64(held) {
			r.sites.photos = append(r.sites.photos, ok(1+i, "cc0"))
		}
		r.fetch()
		// Make it what an earlier version wrote: no way noted.
		name := filepath.Join(r.dir, bird, "about.json")
		raw, _ := os.ReadFile(name)
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatal(err)
		}
		e.INat.Way = 0
		raw, _ = json.Marshal(e)
		if err := os.WriteFile(name, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		r.sites.observations = []fakeObservation{seenBy(10, ok(20, "cc0"))}
		r.clock.add(time.Hour)
		n := r.count()
		got := r.fetch()
		if (r.count() > n) != due {
			t.Errorf("%d held: %d requests", held, r.count()-n)
		}
		if due && (got.INat.Way != photoSearch || len(got.INat.Photos) != held+1) {
			t.Errorf("%d held: %+v", held, got.INat)
		}
		if n = r.count(); r.lib.Want(bird, sci, com) || r.count() != n {
			t.Errorf("%d held: asked a second time", held)
		}
	}
}
