package about

// The manners of asking: one request at a time, spaced out, short of time and
// of size, only over https and only to the hosts named here.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	wikipediaHost = "en.wikipedia.org"
	inatAPIHost   = "api.inaturalist.org"
	inatPageHost  = "www.inaturalist.org" // links only; nothing is fetched from it
	// iNaturalist keeps openly licensed photos in the first and the rest in the
	// second.
	inatOpenHost   = "inaturalist-open-data.s3.amazonaws.com"
	inatStaticHost = "static.inaturalist.org"

	timeout = 10 * time.Second
	// spacing is the least time between two requests, whoever they are to.
	spacing = time.Second
	// Wikimedia allows a program that gives a contact address 200 requests a
	// minute and one that gives none 10. LiferCam gives one (Contact) and still
	// asks slowly: at most 20 a minute.
	wikipediaSpacing = 3 * time.Second
	// pauseDefault is how long a site that says "too many" is left alone when it
	// does not say how long; pauseMax the most it is believed.
	pauseDefault = 5 * time.Minute
	pauseMax     = 24 * time.Hour

	maxRedirects = 3
)

var fetchHosts = map[string]bool{wikipediaHost: true, inatAPIHost: true, inatOpenHost: true, inatStaticHost: true}

var (
	errOff    = errors.New("fetching is turned off")
	errPaused = errors.New("the site asked to be left alone for a while")
)

// skipped says a request was never made, which is no failure to remember.
func skipped(err error) bool {
	return errors.Is(err, errOff) || errors.Is(err, errPaused) || errors.Is(err, context.Canceled)
}

// Contact is the project's address, given to the sites as their rules for
// programs ask. It is the same for every box and is nobody's own address.
const Contact = "lifercam@lifer-list.com"

// UserAgent is what both sites are told the program is: its name, its version
// and the project's contact. It says nothing about whose box it is.
func UserAgent(version string) string {
	return "LiferCam/" + version + " (bird feeder camera program; species pages; " + Contact + ")"
}

// fetcher is used by one goroutine at a time (Library.work).
type fetcher struct {
	client *http.Client
	agent  string
	may    func() bool
	now    func() time.Time
	sleep  func(context.Context, time.Duration) error

	last   time.Time            // when the last request ended
	lastAt map[string]time.Time // the same, by host
	paused map[string]time.Time // hosts left alone until then
}

func newFetcher(o Options, may func() bool) *fetcher {
	return &fetcher{
		client: &http.Client{
			Transport: o.Transport,
			Timeout:   timeout,
			// Redirects are followed by hand, so each is checked and spaced.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		agent: UserAgent(o.Version), may: may, now: o.Now, sleep: o.Sleep,
		lastAt: map[string]time.Time{}, paused: map[string]time.Time{},
	}
}

// httpsAt says an address is https at exactly this host.
func httpsAt(address, host string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host == host && u.User == nil
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

// get fetches one address, following redirects, and refuses a body over limit.
// Answers 200, 304 and 404 come back; anything else is an error. The
// transport asks for gzip and unpacks it by itself, so limit is of the unpacked
// bytes.
func (f *fetcher) get(ctx context.Context, address string, limit int64, header map[string]string) (answer, error) {
	for hop := 0; hop <= maxRedirects; hop++ {
		a, host, err := f.once(ctx, address, limit, header)
		if err != nil {
			return answer{}, err
		}
		switch a.status {
		case http.StatusOK, http.StatusNotModified, http.StatusNotFound:
			return a, nil
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			from, _ := url.Parse(address)
			to, err := from.Parse(a.header.Get("Location"))
			if err != nil || a.header.Get("Location") == "" {
				return answer{}, fmt.Errorf("%s sent a redirect that cannot be followed", host)
			}
			address = to.String()
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			f.paused[host] = f.now().Add(pause(a.header.Get("Retry-After")))
			return answer{}, fmt.Errorf("%s is busy (answer %d)", host, a.status)
		default:
			return answer{}, fmt.Errorf("%s answered %d", host, a.status)
		}
	}
	return answer{}, errors.New("too many redirects")
}

// pause reads a Retry-After header's seconds.
func pause(header string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && n > 0 {
		return time.Duration(min(n, int(pauseMax/time.Second))) * time.Second
	}
	return pauseDefault
}

// once makes one request, waiting its turn first.
func (f *fetcher) once(ctx context.Context, address string, limit int64, header map[string]string) (answer, string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || !fetchHosts[u.Host] {
		return answer{}, "", errors.New("an address outside the two sites was refused")
	}
	host := u.Host
	if !f.may() {
		return answer{}, host, errOff
	}
	now := f.now()
	if now.Before(f.paused[host]) {
		return answer{}, host, errPaused
	}
	var wait time.Duration
	if !f.last.IsZero() {
		wait = f.last.Add(spacing).Sub(now)
	}
	if t, ok := f.lastAt[host]; ok && host == wikipediaHost {
		wait = max(wait, t.Add(wikipediaSpacing).Sub(now))
	}
	if wait > 0 {
		if err := f.sleep(ctx, wait); err != nil {
			return answer{}, host, err
		}
		// The setting may have been turned off while waiting.
		if !f.may() {
			return answer{}, host, errOff
		}
	}
	defer func() {
		f.last = f.now()
		f.lastAt[host] = f.last
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return answer{}, host, errors.New("the address is not valid")
	}
	req.Header.Set("User-Agent", f.agent)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return answer{}, host, ctx.Err()
		}
		return answer{}, host, fmt.Errorf("%s could not be reached", host)
	}
	defer resp.Body.Close()
	a := answer{status: resp.StatusCode, header: resp.Header}
	if resp.StatusCode != http.StatusOK {
		return a, host, nil
	}
	if a.body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1)); err != nil {
		return answer{}, host, fmt.Errorf("the answer from %s was cut off", host)
	}
	if int64(len(a.body)) > limit {
		return answer{}, host, fmt.Errorf("the answer from %s is too large", host)
	}
	return a, host, nil
}
