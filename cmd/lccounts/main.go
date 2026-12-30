// Command lccounts fetches the region counts of the feeder's place from
// LiferList and saves them as the file the `counts` setting reads.
//
//	lccounts -country US -state US-OK [-months 12,1] [-dir ~/lifercam/config]
//	lccounts -all [-country US] [-months 1,2] [-areas FILE] [-rate 2] [-dir FOLDER]
//
// -all fetches every area LiferList covers (birdid.CoveredPlaces) for every
// month into one folder, one file per answer, with one sign-in: it skips files
// already there (so a stopped run is resumed by running it again), keeps to at
// most -rate calls a second, and stops with a plain message on a refusal of the
// sign-in or the rate. lcplaces then packs the folder into the place pack.
//
// It is a bench tool. It signs in the way LiferCull does (the browser sign-in
// with LiferCull's desktop client, owner's OK of 2026-12-24) until LiferCam has
// its own pairing: it prints one address to open in a browser, waits for the
// sign-in to come back to a port on this computer, reads the counts and then
// revokes the sign-in again. Nothing is kept: no token is written to disk,
// printed or put in an error.
//
// Only a country, a state and a month are ever sent. There is no option for a
// coordinate or a place name, on purpose.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/config"
)

// stage is one LiferList to talk to. Bases have no trailing slash.
type stage struct {
	Name     string
	AuthBase string // the sign-in service
	APIBase  string // the API
	ClientID string // LiferCull's desktop client: public, not a secret
	HTTP     *http.Client
}

// dev is LiferList's testing site, the only one this bench tool knows.
func dev() stage {
	return stage{
		Name:     "dev",
		AuthBase: "https://auth.dev.lifer-list.com",
		APIBase:  "https://dev.lifer-list.com",
		ClientID: "510u26qcknlvgi9nsl4p7m6t",
	}
}

const (
	// callbackPath is the path the desktop client's sign-in comes back to.
	callbackPath = "/lifercull/callback"
	userAgent    = "LiferCam-bench/0"
	maxAuthBody  = 64 << 10
	maxCounts    = 4 << 20
)

// client never follows a redirect: a form body holds a code or a token and
// must not be sent again to another address.
func (s stage) client() *http.Client {
	c := http.Client{Timeout: 30 * time.Second}
	if s.HTTP != nil {
		c = *s.HTTP
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

var (
	countryRe = regexp.MustCompile(`^[A-Z]{2}$`)
	stateRe   = regexp.MustCompile(`^[A-Z]{2}-[A-Z0-9]{1,3}$`)
	wordRe    = regexp.MustCompile(`^[a-z_]{1,40}$`)
)

// query is all a request may say.
type query struct {
	Country string
	State   string // "" or "<country>-XX"
	Month   int    // 1 to 12
}

func (q query) valid() error {
	if !countryRe.MatchString(q.Country) {
		return errors.New("the country must be two capital letters, for example US")
	}
	if q.State != "" && (!stateRe.MatchString(q.State) || !strings.HasPrefix(q.State, q.Country+"-")) {
		return errors.New("the state must be the country, a dash and the state's letters, for example US-OK")
	}
	if q.Month < 1 || q.Month > 12 {
		return errors.New("a month must be 1 to 12")
	}
	return nil
}

// place is the query's place as file names and messages spell it.
func (q query) place() string {
	if q.State != "" {
		return q.State
	}
	return q.Country
}

func (q query) fileName() string { return fmt.Sprintf("counts-%s-%d.json", q.place(), q.Month) }

func (q query) address(apiBase string) string {
	u := apiBase + "/api/v1/region-counts?country=" + url.QueryEscape(q.Country)
	if q.State != "" {
		u += "&state=" + url.QueryEscape(q.State)
	}
	return u + "&month=" + strconv.Itoa(q.Month)
}

// parseMonths reads "12,1,2". Empty means the month it is now.
func parseMonths(s string, now time.Time) ([]int, error) {
	if strings.TrimSpace(s) == "" {
		return []int{int(now.Month())}, nil
	}
	var out []int
	for _, part := range strings.Split(s, ",") {
		m, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || m < 1 || m > 12 {
			return nil, errors.New("-months takes months 1 to 12, comma separated")
		}
		out = append(out, m)
	}
	return out, nil
}

func randomB64(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", errors.New("no random numbers available")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeURL(s stage, redirect, state, chal string) string {
	e := url.QueryEscape
	return s.AuthBase + "/oauth2/authorize?response_type=code" +
		"&client_id=" + e(s.ClientID) +
		"&redirect_uri=" + e(redirect) +
		"&scope=" + e("openid email") +
		"&state=" + e(state) +
		"&code_challenge=" + e(chal) +
		"&code_challenge_method=S256"
}

// tokens is what a finished sign-in gives. It lives in memory only.
type tokens struct {
	access  string
	refresh string
}

// safeWord keeps a server's error word only when it is short, lower case
// letters and underscores: nothing else of an answer is ever shown.
func safeWord(s string) string {
	if wordRe.MatchString(s) {
		return s
	}
	return ""
}

func answered(what string, status int, body []byte, field string) error {
	var j map[string]any
	_ = json.Unmarshal(body, &j)
	word, _ := j[field].(string)
	if word = safeWord(word); word != "" {
		return fmt.Errorf("%s answered %d (%s)", what, status, word)
	}
	return fmt.Errorf("%s answered %d", what, status)
}

func postForm(ctx context.Context, s stage, path string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.AuthBase+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, errors.New("the sign-in address is not valid")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.client().Do(req)
	if err != nil {
		return 0, nil, errors.New("could not reach the sign-in service")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAuthBody))
	if err != nil {
		return 0, nil, errors.New("the sign-in service's answer was cut off")
	}
	return resp.StatusCode, body, nil
}

func swapCode(ctx context.Context, s stage, code, redirect, verifier string) (*tokens, error) {
	status, body, err := postForm(ctx, s, "/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {s.ClientID},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, answered("the sign-in service", status, body, "error")
	}
	var a struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if json.Unmarshal(body, &a) != nil || a.Access == "" {
		return nil, errors.New("the sign-in answer has no token")
	}
	return &tokens{access: a.Access, refresh: a.Refresh}, nil
}

// revoke ends the sign-in at the service, so no live token outlasts the run.
func revoke(ctx context.Context, s stage, refresh string) error {
	if refresh == "" {
		return nil
	}
	status, body, err := postForm(ctx, s, "/oauth2/revoke", url.Values{"token": {refresh}, "client_id": {s.ClientID}})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return answered("the sign-in service", status, body, "error")
	}
	return nil
}

const (
	pageHead = `<!doctype html><meta charset="utf-8"><title>LiferCam</title><body style="font-family:sans-serif;max-width:32em;margin:4em auto;padding:0 1em">`
	pageOK   = pageHead + `<h2>Signed in.</h2><p>LiferCam is fetching the counts. You can close this tab.</p>`
	pageNo   = pageHead + `<h2>The sign-in did not finish.</h2><p>Run lccounts again.</p>`
	pageBad  = pageHead + `<h2>This page was not expected.</h2><p>It does not belong to the sign-in LiferCam started. You can close this tab.</p>`
)

func page(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// signIn runs the browser sign-in: it listens on a free port of this computer,
// hands the address to open to onURL, and waits for the browser to come back.
// The code is swapped once and never retried.
func signIn(ctx context.Context, s stage, wait time.Duration, onURL func(string)) (*tokens, error) {
	verifier, err := randomB64(32)
	if err != nil {
		return nil, err
	}
	state, err := randomB64(16)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("could not open the local sign-in port")
	}
	host := fmt.Sprintf("127.0.0.1:%d", ln.Addr().(*net.TCPAddr).Port)
	redirect := "http://" + host + callbackPath

	type result struct {
		t   *tokens
		err error
	}
	results := make(chan result, 1)
	done := make(chan struct{}, 1) // holds one ticket: the first hand-back takes it
	done <- struct{}{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackPath || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if r.Host != host || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			page(w, http.StatusBadRequest, pageBad)
			return
		}
		select {
		case <-done:
		default:
			page(w, http.StatusConflict, pageBad)
			return
		}
		if e := q.Get("error"); e != "" || q.Get("code") == "" {
			page(w, http.StatusOK, pageNo)
			word := safeWord(e)
			if word == "" {
				word = "no code came back"
			}
			results <- result{err: fmt.Errorf("the sign-in was not finished (%s)", word)}
			return
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		t, err := swapCode(sctx, s, q.Get("code"), redirect, verifier)
		cancel()
		if err != nil {
			page(w, http.StatusOK, pageNo)
		} else {
			page(w, http.StatusOK, pageOK)
		}
		results <- result{t: t, err: err}
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			_ = srv.Close()
		}
	}()

	onURL(authorizeURL(s, redirect, state, challenge(verifier)))

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-results:
		return r.t, r.err
	case <-ctx.Done():
		return nil, errors.New("the sign-in was cancelled")
	case <-timer.C:
		return nil, fmt.Errorf("nobody signed in within %s", wait)
	}
}

// statusError is an answer of LiferList that was not a 200. The text is the one
// `answered` makes: the status and, at most, the server's short error word.
type statusError struct {
	Status int
	err    error
}

func (e *statusError) Error() string { return e.err.Error() }
func (e *statusError) Unwrap() error { return e.err }

// fetch reads one region-counts answer and checks that it is the one asked for.
func fetch(ctx context.Context, s stage, access string, q query) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.address(s.APIBase), nil)
	if err != nil {
		return nil, errors.New("the LiferList address is not valid")
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, errors.New("could not reach LiferList")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCounts+1))
	if err != nil {
		return nil, errors.New("LiferList's answer was cut off")
	}
	if resp.StatusCode != http.StatusOK {
		if len(body) > maxAuthBody {
			body = nil
		}
		return nil, &statusError{Status: resp.StatusCode, err: answered("LiferList", resp.StatusCode, body, "code")}
	}
	if len(body) > maxCounts {
		return nil, errors.New("LiferList's answer is too large")
	}
	return body, nil
}

// save writes an answer beside its final name, reads it back the way the
// program will, and only then gives it its name. It returns one line about it.
func save(dir string, q query, body []byte) (string, error) {
	path := filepath.Join(dir, q.fileName())
	tmp := path + ".new"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return "", fmt.Errorf("could not write %s: %w", tmp, err)
	}
	c, err := birdid.ReadCounts(tmp)
	if err == nil {
		got := ""
		if c.State != nil {
			got = *c.State
		}
		switch {
		case c.Country != q.Country || got != q.State || c.Month != q.Month:
			err = errors.New("the answer is not the one asked for")
		case !c.Usable():
			err = fmt.Errorf("the answer lists only %d species: too few to use", len(c.List))
		}
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("could not write %s: %w", path, err)
	}
	n := func(t *birdid.CountsTable) string {
		if t == nil {
			return "none"
		}
		return fmt.Sprintf("%.0f records, %d species", t.N, len(t.Records))
	}
	return fmt.Sprintf("%s: edition %s, %d species on the country list; state this month: %s; country this month: %s",
		path, c.Edition, len(c.List), n(c.Tables.StateMonth), n(c.Tables.CountryMonth)), nil
}

// session signs in, runs work with the access token and revokes the sign-in
// again, whatever work did. out gets the lines for the person.
func session(ctx context.Context, s stage, wait time.Duration, out io.Writer, work func(access string) error) error {
	t, err := signIn(ctx, s, wait, func(u string) {
		fmt.Fprintf(out, "Open this address in a browser and sign in to LiferList (%s):\n\n%s\n\nWaiting up to %s...\n", s.Name, u, wait)
	})
	if err != nil {
		return err
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := revoke(rctx, s, t.refresh); err != nil {
			fmt.Fprintln(out, "The sign-in could not be revoked:", err)
		} else {
			fmt.Fprintln(out, "Signed out again.")
		}
	}()
	fmt.Fprintln(out, "Signed in.")
	return work(t.access)
}

// checkFolder fails when the folder is not there.
func checkFolder(dir string) error {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("the folder %s does not exist", dir)
	}
	return nil
}

// run does the whole job. out gets the lines for the person.
func run(ctx context.Context, s stage, qs []query, dir string, wait time.Duration, out io.Writer) error {
	for _, q := range qs {
		if err := q.valid(); err != nil {
			return err
		}
	}
	if err := checkFolder(dir); err != nil {
		return err
	}
	return session(ctx, s, wait, out, func(access string) error {
		for _, q := range qs {
			body, err := fetch(ctx, s, access, q)
			if err != nil {
				return fmt.Errorf("%s, month %d: %w", q.place(), q.Month, err)
			}
			line, err := save(dir, q, body)
			if err != nil {
				return fmt.Errorf("%s, month %d: %w", q.place(), q.Month, err)
			}
			fmt.Fprintln(out, line)
		}
		return nil
	})
}

// allQueries is every answer to fetch for the areas and months: each area's
// months together, in the order of the areas.
func allQueries(areas []birdid.CoveredPlace, months []int) []query {
	var qs []query
	for _, a := range areas {
		for _, m := range months {
			qs = append(qs, query{Country: a.Country, State: a.State, Month: m})
		}
	}
	return qs
}

// parseAreas reads an areas file: one area a line, a country ("US") or a state
// ("US-OK"); blank lines and everything after a # are ignored. A country line
// asks for the country's own answer, not its states.
func parseAreas(text string) ([]birdid.CoveredPlace, error) {
	var out []birdid.CoveredPlace
	seen := map[string]bool{}
	for n, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		a := birdid.CoveredPlace{Country: line}
		if c, _, ok := strings.Cut(line, "-"); ok {
			a = birdid.CoveredPlace{Country: c, State: line}
		}
		if err := (query{Country: a.Country, State: a.State, Month: 1}).valid(); err != nil {
			return nil, fmt.Errorf("line %d of the areas file: %w", n+1, err)
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, errors.New("the areas file lists no area")
	}
	return out, nil
}

// pacer keeps calls at least interval apart.
type pacer struct {
	interval time.Duration
	last     time.Time
}

func (p *pacer) wait(ctx context.Context) error {
	if !p.last.IsZero() {
		if d := time.Until(p.last.Add(p.interval)); d > 0 {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
				return errors.New("cancelled")
			}
		}
	}
	p.last = time.Now()
	return nil
}

// maxFailsInARow ends a run that keeps failing for another reason than a
// refusal (LiferList down, no network).
const maxFailsInARow = 5

// runAll fetches every answer in qs with one sign-in, one file each. A file
// already in dir is skipped, so a stopped run is resumed by running it again.
// At most rate calls a second are made. A refusal of the sign-in (401, 403) or
// of the rate (429) stops the run at once with a plain message; so do five
// failures in a row. Any other single failure is noted, the run goes on and the
// end says how many there were (and returns an error). The sign-in is revoked
// at the end whatever happened.
func runAll(ctx context.Context, s stage, qs []query, dir string, wait time.Duration, rate float64, out io.Writer) error {
	if !(rate > 0) || rate > 50 {
		return errors.New("-rate must be above 0 and at most 50 calls a second")
	}
	for _, q := range qs {
		if err := q.valid(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("the folder %s cannot be made", dir)
	}
	var todo []query
	for _, q := range qs {
		if st, err := os.Stat(filepath.Join(dir, q.fileName())); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			continue
		}
		todo = append(todo, q)
	}
	skipped := len(qs) - len(todo)
	fmt.Fprintf(out, "%d answers wanted, %d already in %s, %d to fetch at most %g a second.\n", len(qs), skipped, dir, len(todo), rate)
	if len(todo) == 0 {
		fmt.Fprintln(out, "Nothing to fetch.")
		return nil
	}
	pace := &pacer{interval: time.Duration(float64(time.Second) / rate)}
	return session(ctx, s, wait, out, func(access string) error {
		var failed []string
		inARow, done := 0, 0
		for i, q := range todo {
			if err := pace.wait(ctx); err != nil {
				return err
			}
			tag := fmt.Sprintf("[%d/%d] %s, month %d", i+1, len(todo), q.place(), q.Month)
			body, err := fetch(ctx, s, access, q)
			if err == nil {
				_, err = save(dir, q, body)
			}
			var se *statusError
			switch {
			case err == nil:
				done++
				inARow = 0
				fmt.Fprintf(out, "%s: saved %s (%d KB)\n", tag, q.fileName(), (len(body)+1023)/1024)
				continue
			case errors.As(err, &se) && (se.Status == http.StatusUnauthorized || se.Status == http.StatusForbidden):
				return fmt.Errorf("%s: LiferList refused the sign-in (%d). Stopped after %d saved; run the same command again to carry on", tag, se.Status, done)
			case errors.As(err, &se) && se.Status == http.StatusTooManyRequests:
				return fmt.Errorf("%s: LiferList says too many calls (429). Stopped after %d saved; run it again with a lower -rate to carry on", tag, done)
			}
			inARow++
			failed = append(failed, fmt.Sprintf("%s, month %d", q.place(), q.Month))
			fmt.Fprintf(out, "%s: failed: %v\n", tag, err)
			if inARow >= maxFailsInARow {
				return fmt.Errorf("%d failures in a row; stopped after %d saved. Run it again to carry on", inARow, done)
			}
		}
		fmt.Fprintf(out, "Fetched %d answers, %d failed.\n", done, len(failed))
		if len(failed) > 0 {
			return fmt.Errorf("%d answers failed (%s); run it again to try those again", len(failed), strings.Join(failed, "; "))
		}
		return nil
	})
}

const usageText = `usage: lccounts -country US [-state US-OK] [-months 12,1] [-dir FOLDER]
       lccounts -all [-country US] [-months 1,2] [-areas FILE] [-rate 2] [-dir FOLDER]`

func main() {
	country := flag.String("country", "", "the feeder's country, two capital letters (US); with -all, only that country")
	state := flag.String("state", "", "the feeder's state or province (US-OK); empty for the whole country")
	months := flag.String("months", "", "months to fetch, 1 to 12, comma separated (default: this month; with -all, all twelve)")
	dir := flag.String("dir", "~/lifercam/config", "folder the counts files go in")
	wait := flag.Duration("wait", 5*time.Minute, "how long to wait for the sign-in")
	all := flag.Bool("all", false, "fetch every covered area for every month, one file each, skipping files already there")
	areas := flag.String("areas", "", "with -all: a file listing the areas to fetch (US, US-OK, one a line) instead of the built-in list")
	rate := flag.Float64("rate", 2, "with -all: at most this many calls a second")
	flag.Parse()
	ms, err := parseMonths(*months, time.Now())
	if *all && strings.TrimSpace(*months) == "" {
		ms, err = allMonths, nil
	}
	bad := err != nil || flag.NArg() != 0 || (!*all && *country == "") || (*all && *state != "")
	if bad {
		if err != nil {
			fmt.Fprintln(os.Stderr, "lccounts:", err)
		}
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
	if *all {
		list := birdid.CoveredPlaces()
		if *areas != "" {
			raw, err := os.ReadFile(config.Expand(*areas))
			if err == nil {
				list, err = parseAreas(string(raw))
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "lccounts:", err)
				os.Exit(2)
			}
		}
		if *country != "" {
			var keep []birdid.CoveredPlace
			for _, a := range list {
				if a.Country == *country {
					keep = append(keep, a)
				}
			}
			if len(keep) == 0 {
				fmt.Fprintln(os.Stderr, "lccounts: no area of that country is on the list")
				os.Exit(2)
			}
			list = keep
		}
		if err := runAll(context.Background(), dev(), allQueries(list, ms), config.Expand(*dir), *wait, *rate, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "lccounts:", err)
			os.Exit(1)
		}
		return
	}
	var qs []query
	for _, m := range ms {
		qs = append(qs, query{Country: *country, State: *state, Month: m})
	}
	if err := run(context.Background(), dev(), qs, config.Expand(*dir), *wait, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "lccounts:", err)
		os.Exit(1)
	}
}

var allMonths = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
