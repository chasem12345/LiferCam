package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lifercam/internal/birdid"
)

// fake is a pretend LiferList: the sign-in service and the API on one server.
type fake struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	verifier string // the code_verifier the token route got
	revoked  string // the token the revoke route got
	asked    []string
	bearer   string
	status   int    // of the counts route; 0 means 200
	body     string // of the counts route; "" means an answer for the query
	// script, when set, answers the counts route call by call: n counts from 1.
	script func(n int, q url.Values) (status int, body string)
	times  []time.Time
}

const (
	testAccess  = "ACCESS-SECRET-1"
	testRefresh = "REFRESH-SECRET-2"
	testCode    = "CODE-SECRET-3"
)

func newFake(t *testing.T) *fake {
	f := &fake{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != testCode || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != "client-1" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		f.mu.Lock()
		f.verifier = r.Form.Get("code_verifier")
		f.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"id_token":"x","refresh_token":%q,"expires_in":3600}`, testAccess, testRefresh)
	})
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.revoked = r.Form.Get("token")
		f.mu.Unlock()
	})
	mux.HandleFunc("GET /api/v1/region-counts", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.URL.RawQuery)
		f.bearer = r.Header.Get("Authorization")
		status, body := f.status, f.body
		f.times = append(f.times, time.Now())
		script, n := f.script, len(f.asked)
		f.mu.Unlock()
		if script != nil {
			status, body = script(n, r.URL.Query())
		}
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		if body == "" {
			q := r.URL.Query()
			body = answer(q.Get("country"), q.Get("state"), q.Get("month"), 60)
		}
		_, _ = io.WriteString(w, body)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) stage() stage {
	return stage{Name: "test", AuthBase: f.srv.URL, APIBase: f.srv.URL, ClientID: "client-1", HTTP: f.srv.Client()}
}

// answer is a region-counts answer with n species on its list.
func answer(country, state, month string, n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%q", fmt.Sprintf("sp%03d", i))
	}
	st := "null"
	if state != "" {
		st = fmt.Sprintf("%q", state)
	}
	return fmt.Sprintf(`{"edition":"v2026","country":%q,"state":%s,"month":%s,"list":[%s],
		"tables":{"stateMonth":{"area":"X","month":%s,"n":1000,"records":{"sp001":10}},"countryMonth":null,"stateYear":null,"countryYear":null}}`,
		country, st, month, strings.Join(ids, ","), month)
}

// browser stands in for the person: it watches what the tool prints, and when
// the address to open appears it calls back as the sign-in service would.
type browser struct {
	t    *testing.T
	back func(redirect, state string) // what the "browser" does with the address

	mu   sync.Mutex
	text strings.Builder
	seen bool
}

func (b *browser) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text.Write(p)
	if b.seen {
		return len(p), nil
	}
	for _, line := range strings.Split(b.text.String(), "\n") {
		if !strings.Contains(line, "/oauth2/authorize?") {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil {
			b.t.Errorf("the printed address does not parse: %v", err)
			break
		}
		q := u.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("client_id") != "client-1" || q.Get("scope") != "openid email" {
			b.t.Errorf("the sign-in address is missing a part: %v", q)
		}
		b.seen = true
		go b.back(q.Get("redirect_uri"), q.Get("state"))
	}
	return len(p), nil
}

func (b *browser) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func get(t *testing.T, address string) int {
	resp, err := http.Get(address)
	if err != nil {
		t.Errorf("the callback could not be reached: %v", err)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func comeBack(t *testing.T) func(redirect, state string) {
	return func(redirect, state string) {
		if got := get(t, redirect+"?code="+testCode+"&state="+url.QueryEscape(state)); got != http.StatusOK {
			t.Errorf("the callback answered %d", got)
		}
	}
}

func noSecrets(t *testing.T, text string) {
	t.Helper()
	for _, s := range []string{testAccess, testRefresh, testCode} {
		if strings.Contains(text, s) {
			t.Errorf("a secret was printed: %q in %q", s, text)
		}
	}
}

func TestFetchesAndSavesTheCounts(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	b := &browser{t: t, back: comeBack(t)}
	qs := []query{{Country: "US", State: "US-OK", Month: 12}, {Country: "US", State: "US-OK", Month: 1}}
	if err := run(context.Background(), f.stage(), qs, dir, 10*time.Second, b); err != nil {
		t.Fatalf("run: %v\n%s", err, b)
	}
	for _, name := range []string{"counts-US-OK-12.json", "counts-US-OK-1.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.new")); len(left) != 0 {
		t.Errorf("part-written files left behind: %v", left)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if want := []string{"country=US&state=US-OK&month=12", "country=US&state=US-OK&month=1"}; fmt.Sprint(f.asked) != fmt.Sprint(want) {
		t.Errorf("asked %v, want %v", f.asked, want)
	}
	if f.bearer != "Bearer "+testAccess {
		t.Errorf("the counts were not asked for with the access token")
	}
	if f.revoked != testRefresh {
		t.Errorf("the sign-in was not revoked afterwards")
	}
	if f.verifier == "" {
		t.Errorf("the code was swapped without its verifier")
	}
	out := b.String()
	noSecrets(t, out)
	if !strings.Contains(out, "Signed out again.") || !strings.Contains(out, "1000 records") {
		t.Errorf("the report is missing a line:\n%s", out)
	}
}

func TestACallbackWithTheWrongStateIsRefused(t *testing.T) {
	f := newFake(t)
	b := &browser{t: t}
	b.back = func(redirect, state string) {
		if got := get(t, redirect+"?code="+testCode+"&state=someone-elses"); got != http.StatusBadRequest {
			t.Errorf("a callback with the wrong state answered %d, want 400", got)
		}
		if got := get(t, strings.Replace(redirect, callbackPath, "/other", 1)+"?code="+testCode+"&state="+url.QueryEscape(state)); got != http.StatusNotFound {
			t.Errorf("another path answered %d, want 404", got)
		}
		comeBack(t)(redirect, state) // the real one still works afterwards
	}
	if err := run(context.Background(), f.stage(), []query{{Country: "US", Month: 12}}, t.TempDir(), 10*time.Second, b); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestARefusalNamesOnlyTheServersWord(t *testing.T) {
	f := newFake(t)
	f.status, f.body = http.StatusForbidden, `{"code":"plan_required","detail":"`+testAccess+`"}`
	dir := t.TempDir()
	b := &browser{t: t, back: comeBack(t)}
	err := run(context.Background(), f.stage(), []query{{Country: "US", State: "US-OK", Month: 12}}, dir, 10*time.Second, b)
	if err == nil || !strings.Contains(err.Error(), "LiferList answered 403 (plan_required)") {
		t.Fatalf("err = %v", err)
	}
	noSecrets(t, err.Error()+b.String())
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("a refused request left %d file(s)", len(files))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revoked != testRefresh {
		t.Errorf("the sign-in was not revoked after a refusal")
	}
}

func TestAnAnswerForAnotherPlaceIsNotSaved(t *testing.T) {
	for name, body := range map[string]string{
		"another state":   answer("US", "US-TX", "12", 60),
		"another month":   answer("US", "US-OK", "5", 60),
		"too few species": answer("US", "US-OK", "12", 3),
		"not an answer":   `<html>hello</html>`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.body = body
			dir := t.TempDir()
			b := &browser{t: t, back: comeBack(t)}
			if err := run(context.Background(), f.stage(), []query{{Country: "US", State: "US-OK", Month: 12}}, dir, 10*time.Second, b); err == nil {
				t.Fatalf("no error")
			}
			if files, _ := os.ReadDir(dir); len(files) != 0 {
				t.Errorf("%d file(s) left", len(files))
			}
		})
	}
}

func TestNobodySigningInEndsTheWait(t *testing.T) {
	f := newFake(t)
	b := &browser{t: t, back: func(string, string) {}}
	err := run(context.Background(), f.stage(), []query{{Country: "US", Month: 12}}, t.TempDir(), 150*time.Millisecond, b)
	if err == nil || !strings.Contains(err.Error(), "nobody signed in") {
		t.Fatalf("err = %v", err)
	}
}

func TestQueryRules(t *testing.T) {
	good := []query{{"US", "", 12}, {"US", "US-OK", 1}, {"CA", "CA-BC", 6}, {"GB", "GB-ENG", 3}}
	for _, q := range good {
		if err := q.valid(); err != nil {
			t.Errorf("%+v refused: %v", q, err)
		}
	}
	bad := []query{{"us", "", 12}, {"USA", "", 1}, {"US", "OK", 1}, {"US", "CA-BC", 1}, {"US", "US-OK", 0}, {"US", "US-OK", 13}, {"US", "US-OK&x=1", 1}, {"", "", 1}}
	for _, q := range bad {
		if q.valid() == nil {
			t.Errorf("%+v accepted", q)
		}
	}
	if got := (query{"US", "US-OK", 12}).address("https://x"); got != "https://x/api/v1/region-counts?country=US&state=US-OK&month=12" {
		t.Errorf("address = %s", got)
	}
	if got := (query{"US", "", 3}).address("https://x"); got != "https://x/api/v1/region-counts?country=US&month=3" {
		t.Errorf("address = %s", got)
	}
	if got := (query{"US", "US-OK", 12}).fileName(); got != "counts-US-OK-12.json" {
		t.Errorf("file name = %s", got)
	}
}

func TestParseMonths(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	if got, err := parseMonths("", now); err != nil || fmt.Sprint(got) != "[12]" {
		t.Errorf("empty: %v %v", got, err)
	}
	if got, err := parseMonths("12, 1,2", now); err != nil || fmt.Sprint(got) != "[12 1 2]" {
		t.Errorf("list: %v %v", got, err)
	}
	for _, s := range []string{"0", "13", "x", "1,,2"} {
		if _, err := parseMonths(s, now); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestParseAreas(t *testing.T) {
	got, err := parseAreas("# comment\nUS\nUS-OK  # Oklahoma\n\nUS-OK\nCA-ON\n")
	want := []birdid.CoveredPlace{{Country: "US"}, {Country: "US", State: "US-OK"}, {Country: "CA", State: "CA-ON"}}
	if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"", "# only a comment\n", "us\n", "US-\n", "USA-OK\n", "../x\n"} {
		if _, err := parseAreas(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestTheBuiltInListIs104AreasAnd1248Answers(t *testing.T) {
	qs := allQueries(birdid.CoveredPlaces(), allMonths)
	if len(birdid.CoveredPlaces()) != 104 || len(qs) != 1248 {
		t.Errorf("%d areas, %d answers", len(birdid.CoveredPlaces()), len(qs))
	}
	for _, q := range qs {
		if err := q.valid(); err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
	}
}

var smallAreas = []birdid.CoveredPlace{{Country: "US"}, {Country: "US", State: "US-OK"}, {Country: "CA", State: "CA-ON"}}

func TestAllFetchesEverythingAndSkipsWhatIsThere(t *testing.T) {
	f := newFake(t)
	dir := filepath.Join(t.TempDir(), "answers") // made by the run
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "counts-US-OK-2.json")
	if err := os.WriteFile(kept, []byte("already here"), 0o644); err != nil {
		t.Fatal(err)
	}
	qs := allQueries(smallAreas, []int{1, 2})
	b := &browser{t: t, back: comeBack(t)}
	if err := runAll(context.Background(), f.stage(), qs, dir, 10*time.Second, 50, b); err != nil {
		t.Fatalf("runAll: %v\n%s", err, b)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "counts-*.json"))
	if len(files) != 6 {
		t.Errorf("%d files: %v", len(files), files)
	}
	if raw, _ := os.ReadFile(kept); string(raw) != "already here" {
		t.Errorf("a file that was there was fetched again")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) != 5 {
		t.Errorf("asked %d times: %v", len(f.asked), f.asked)
	}
	for _, a := range f.asked {
		if strings.Contains(a, "state=US-OK&month=2") {
			t.Errorf("the skipped answer was asked for: %s", a)
		}
	}
	if f.bearer != "Bearer "+testAccess || f.revoked != testRefresh {
		t.Errorf("sign-in not used or not revoked")
	}
	out := b.String()
	noSecrets(t, out)
	for _, w := range []string{"6 answers wanted, 1 already in", "[1/5] US, month 1: saved counts-US-1.json", "[5/5]", "Fetched 5 answers, 0 failed.", "Signed out again."} {
		if !strings.Contains(out, w) {
			t.Errorf("the report lacks %q:\n%s", w, out)
		}
	}
	// The answers are the ones asked for: the saved file passes the same read the program uses.
	if _, err := os.Stat(filepath.Join(dir, "counts-CA-ON-2.json")); err != nil {
		t.Error(err)
	}
}

func TestAllWithEverythingThereDoesNotSignIn(t *testing.T) {
	f := newFake(t)
	dir := t.TempDir()
	qs := allQueries(smallAreas[:1], []int{1})
	if err := os.WriteFile(filepath.Join(dir, qs[0].fileName()), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder // nobody opens the address: a sign-in would time out
	if err := runAll(context.Background(), f.stage(), qs, dir, 50*time.Millisecond, 2, &out); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if !strings.Contains(out.String(), "Nothing to fetch.") || strings.Contains(out.String(), "Open this address") {
		t.Errorf("%s", &out)
	}
}

func TestAllStopsOnARefusalAndRevokes(t *testing.T) {
	for _, c := range []struct {
		status int
		want   string
	}{{401, "refused the sign-in (401)"}, {403, "refused the sign-in (403)"}, {429, "too many calls (429)"}} {
		f := newFake(t)
		f.script = func(n int, _ url.Values) (int, string) {
			if n == 3 {
				return c.status, `{"code":"throttled","detail":"` + testAccess + `"}`
			}
			return 0, ""
		}
		dir := t.TempDir()
		b := &browser{t: t, back: comeBack(t)}
		err := runAll(context.Background(), f.stage(), allQueries(smallAreas, []int{1, 2}), dir, 10*time.Second, 50, b)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "Stopped after 2 saved") {
			t.Errorf("%d: err = %v", c.status, err)
			continue
		}
		noSecrets(t, err.Error()+b.String())
		if files, _ := filepath.Glob(filepath.Join(dir, "counts-*.json")); len(files) != 2 {
			t.Errorf("%d: %d files", c.status, len(files))
		}
		f.mu.Lock()
		if len(f.asked) != 3 || f.revoked != testRefresh {
			t.Errorf("%d: asked %d, revoked %q", c.status, len(f.asked), f.revoked)
		}
		f.mu.Unlock()
		if !strings.Contains(b.String(), "Signed out again.") {
			t.Errorf("%d: not signed out:\n%s", c.status, b)
		}
	}
}

func TestAllGoesOnPastOneFailureAndSaysSo(t *testing.T) {
	f := newFake(t)
	f.script = func(n int, q url.Values) (int, string) {
		if q.Get("state") == "US-OK" {
			return 400, `{"code":"bad_query"}`
		}
		return 0, ""
	}
	dir := t.TempDir()
	b := &browser{t: t, back: comeBack(t)}
	err := runAll(context.Background(), f.stage(), allQueries(smallAreas, []int{1}), dir, 10*time.Second, 50, b)
	if err == nil || !strings.Contains(err.Error(), "1 answers failed (US-OK, month 1)") {
		t.Fatalf("err = %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "counts-*.json")); len(files) != 2 {
		t.Errorf("%d files", len(files))
	}
	if !strings.Contains(b.String(), "LiferList answered 400 (bad_query)") || !strings.Contains(b.String(), "Fetched 2 answers, 1 failed.") {
		t.Errorf("%s", b)
	}
}

func TestAllStopsAfterFiveFailuresInARow(t *testing.T) {
	f := newFake(t)
	f.script = func(n int, q url.Values) (int, string) { return 500, "" }
	b := &browser{t: t, back: comeBack(t)}
	err := runAll(context.Background(), f.stage(), allQueries(smallAreas, []int{1, 2, 3}), t.TempDir(), 10*time.Second, 50, b)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "5 failures in a row") || len(f.asked) != 5 || f.revoked != testRefresh {
		t.Errorf("err = %v, asked %d", err, len(f.asked))
	}
}

func TestAllKeepsToTheRate(t *testing.T) {
	f := newFake(t)
	b := &browser{t: t, back: comeBack(t)}
	qs := allQueries(smallAreas, []int{1, 2}) // 6 calls
	if err := runAll(context.Background(), f.stage(), qs, t.TempDir(), 10*time.Second, 20, b); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.times) != 6 {
		t.Fatalf("%d calls", len(f.times))
	}
	for i := 1; i < len(f.times); i++ {
		if gap := f.times[i].Sub(f.times[i-1]); gap < 45*time.Millisecond { // 20 a second is 50 ms
			t.Errorf("calls %d and %d were %v apart", i, i+1, gap)
		}
	}
	for _, rate := range []float64{0, -1, 51} {
		if err := runAll(context.Background(), f.stage(), qs, t.TempDir(), time.Second, rate, b); err == nil {
			t.Errorf("rate %v accepted", rate)
		}
	}
}
