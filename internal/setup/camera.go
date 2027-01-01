package setup

// Adding and changing a camera. What the form sends is turned into stream
// addresses, the streams are looked at, and the outcome is held here as a draft
// until it is saved. The page carries only the draft's token: the password
// never goes back to the browser.

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"lifercam/internal/capture"
	"lifercam/internal/config"
	"lifercam/internal/web"
)

const (
	draftLife = 10 * time.Minute
	draftMax  = 16
	nameMax   = 40
	// authMax is what ffmpeg has room for: the user name and password together,
	// as written in the address.
	authMax = 127
)

// The brands, and the paths their makers give for the small and the large
// stream. Which is which is never taken on trust: the sizes are measured.
const (
	brandReolink   = "reolink"
	brandAmcrest   = "amcrest"
	brandHikvision = "hikvision"
	brandTapo      = "tapo"
	brandOther     = "other"
)

type pathQuery struct{ path, query string }

// brandPaths lists each brand's stream pairs, the usual small stream first. A
// later pair is tried only when nothing of the one before it works.
var brandPaths = map[string][][2]pathQuery{
	brandReolink: {
		{{path: "/Preview_01_sub"}, {path: "/Preview_01_main"}},
		{{path: "/h264Preview_01_sub"}, {path: "/h264Preview_01_main"}},
	},
	brandHikvision: {{{path: "/Streaming/Channels/102"}, {path: "/Streaming/Channels/101"}}},
	brandAmcrest: {{
		{path: "/cam/realmonitor", query: "channel=1&subtype=1"},
		{path: "/cam/realmonitor", query: "channel=1&subtype=0"},
	}},
	brandTapo: {{{path: "/stream2"}, {path: "/stream1"}}},
}

// draft is one camera as typed, and what a test found. It holds the password,
// so it stays in memory and nothing in it is shown but what form picks out.
type draft struct {
	at       time.Time
	original string
	name     string
	brand    string
	address  string
	user     string
	password string

	smallShown, largeShown string // "other": as shown, with no password
	smallFull, largeFull   string // "other": as typed, to test again with
	keepSmall, keepLarge   bool   // not shown: an empty box keeps it

	url, largeURL string // what Save writes, after a good test
	hosts         []string
	result        *web.TestResult
	still         []byte
	problem       string
}

func newToken() string {
	var b [16]byte
	rand.Read(b[:]) //nolint:errcheck // it never fails
	return hex.EncodeToString(b[:])
}

// keep files a draft under a new token, dropping the one it replaces, those
// that are too old and, if there are many, the oldest.
func (s *Setup) keep(d *draft, replaces string) string {
	token := newToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.drafts, replaces)
	s.sweep()
	for len(s.drafts) >= draftMax {
		oldest := ""
		for k, v := range s.drafts {
			if oldest == "" || v.at.Before(s.drafts[oldest].at) {
				oldest = k
			}
		}
		delete(s.drafts, oldest)
	}
	d.at = s.o.Now()
	s.drafts[token] = d
	return token
}

// sweep drops drafts that are too old. The caller holds mu.
func (s *Setup) sweep() {
	for k, v := range s.drafts {
		if s.o.Now().Sub(v.at) >= draftLife {
			delete(s.drafts, k)
		}
	}
}

// draftOf is the draft a token stands for, nil when there is none.
func (s *Setup) draftOf(token string) *draft {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep()
	return s.drafts[token]
}

func (s *Setup) camera(name string) (config.Camera, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Camera(name)
}

// Still is the picture a test took.
func (s *Setup) Still(token string) ([]byte, bool) {
	d := s.draftOf(token)
	if d == nil || len(d.still) == 0 {
		return nil, false
	}
	return d.still, true
}

// ---- what the page shows ----

// Form is the camera page for adding, changing or a tested draft.
func (s *Setup) Form(name, token string) (web.CameraForm, error) {
	if token != "" {
		d := s.draftOf(token)
		if d == nil {
			return web.CameraForm{Brand: brandReolink,
				Missing: "That test is no longer kept (they are kept for 10 minutes). Start again."}, nil
		}
		has := d.password != ""
		if cam, ok := s.camera(d.original); ok && d.original != "" {
			has = has || passwordOf(cam.URL) != ""
		}
		listens := true
		if cam, ok := s.camera(d.original); ok {
			listens = cam.Listens()
		}
		return web.CameraForm{Listen: listens, Original: d.original, Name: d.name, Brand: d.brand, Address: d.address, User: d.user,
			SmallURL: d.smallShown, LargeURL: d.largeShown, KeepSmall: d.keepSmall, KeepLarge: d.keepLarge,
			HasPassword: has, Token: token, Problem: d.problem, Result: d.result}, nil
	}
	if name == "" {
		return web.CameraForm{Brand: brandReolink}, nil
	}
	cam, ok := s.camera(name)
	if !ok {
		return web.CameraForm{}, web.ErrNoCamera
	}
	f := web.CameraForm{Listen: cam.Listens(), Original: cam.Name, Name: cam.Name, Brand: brandOf(cam), HasPassword: passwordOf(cam.URL) != ""}
	u, err := url.Parse(cam.URL)
	if err == nil && u.User != nil {
		f.User = u.User.Username()
	}
	if f.Brand != brandOther {
		f.Address = u.Host
		return f, nil
	}
	f.SmallURL, f.KeepSmall = shown(cam.URL)
	f.LargeURL, f.KeepLarge = shown(cam.LargeURL)
	return f, nil
}

func passwordOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.User == nil {
		return ""
	}
	p, _ := u.User.Password()
	return p
}

// secretWords mark an address that carries a password outside the user name
// part, as some cameras want it.
var secretWords = regexp.MustCompile(`(?i)pass|pwd|token|auth|key=`)

// shown is a saved or pasted address as the page may show it: without the user
// name and password. keep is true when even that is not safe to show.
func shown(address string) (text string, keep bool) {
	if address == "" {
		return "", false
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return "", true
	}
	password := ""
	if u.User != nil {
		password, _ = u.User.Password()
	}
	u.User = nil
	text = u.String()
	plain, err := url.PathUnescape(text)
	if err != nil {
		plain = text
	}
	if secretWords.MatchString(plain) || (len(password) >= 3 && strings.Contains(plain, password)) {
		return "", true
	}
	return text, false
}

// brandOf is the brand to show for a saved camera. It is only a named brand
// when both addresses are that brand's own, so that testing and saving again
// never swaps a hand-written address for another.
func brandOf(cam config.Camera) string {
	small, err := url.Parse(cam.URL)
	if err != nil || small.Scheme != "rtsp" || cam.Brand == brandOther {
		return brandOther
	}
	fits := func(brand, address string) bool {
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "rtsp" || u.Host != small.Host || u.User.String() != small.User.String() {
			return false
		}
		for _, pair := range brandPaths[brand] {
			for _, p := range pair {
				if u.Path == p.path && u.RawQuery == p.query {
					return true
				}
			}
		}
		return false
	}
	for _, b := range []string{cam.Brand, brandReolink, brandHikvision, brandAmcrest, brandTapo} {
		if fits(b, cam.URL) && (cam.LargeURL == "" || fits(b, cam.LargeURL)) {
			return b
		}
	}
	return brandOther
}

// ---- reading what was typed ----

var hostName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// hostPort reads the camera's address on the network: a host or an IP address,
// with an optional port.
func hostPort(typed string) (string, error) {
	t := strings.TrimSpace(typed)
	bad := errors.New("That does not look like a camera's address. Type something like 192.168.1.40.")
	switch {
	case t == "":
		return "", errors.New("Type the camera's address on your network, like 192.168.1.40.")
	case strings.Contains(t, "://"):
		return "", errors.New("Type only the camera's address, like 192.168.1.40. To paste a full address, choose Other.")
	}
	if ip, err := netip.ParseAddr(t); err == nil {
		switch {
		case ip.Zone() != "":
			return "", bad
		case ip.Is6():
			return "[" + t + "]", nil
		}
		return t, nil
	}
	host, port := t, ""
	if strings.ContainsAny(t, ":[") {
		var err error
		if host, port, err = net.SplitHostPort(t); err != nil {
			return "", bad
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errors.New("The number after the colon is the port: it must be 1 to 65535.")
		}
	}
	if ip, err := netip.ParseAddr(host); err != nil || ip.Zone() != "" {
		if !hostName.MatchString(host) {
			return "", bad
		}
	}
	if port == "" {
		return host, nil
	}
	return net.JoinHostPort(host, port), nil
}

// pastedAddress reads a whole address typed for "other". The errors never
// repeat it.
func pastedAddress(typed string) (*url.URL, error) {
	unreadable := errors.New("That address could not be read. Take the user name and password out of it and type them in their own boxes.")
	u, err := url.Parse(strings.TrimSpace(typed))
	if err != nil {
		return nil, unreadable
	}
	if u.Scheme != "rtsp" && u.Scheme != "rtsps" {
		return nil, errors.New("A stream address must start with rtsp:// or rtsps://.")
	}
	// A "#", "/" or "?" left unwritten in a password cuts the address short and
	// leaves the "@" further on.
	if u.Host == "" || u.Fragment != "" || strings.Contains(u.EscapedPath(), "@") || strings.Contains(u.RawQuery, "@") {
		return nil, unreadable
	}
	return u, nil
}

// hostKey is where an address leads, for telling whether a kept password would
// go to the same place as before.
func hostKey(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "554"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// held is a password typed or saved earlier, and the hosts it was for.
type held struct {
	password string
	hosts    []string
}

// heldFor finds the password an empty password box stands for: the draft's,
// else the saved camera's.
func (s *Setup) heldFor(prior *draft, original string) held {
	if prior != nil && prior.password != "" {
		return held{prior.password, prior.hosts}
	}
	cam, ok := s.camera(original)
	if !ok || original == "" {
		return held{}
	}
	var h held
	for _, a := range []string{cam.URL, cam.LargeURL} {
		u, err := url.Parse(a)
		if err != nil || u.Host == "" {
			continue
		}
		if p := passwordOf(a); p != "" {
			h.password = cmp.Or(h.password, p)
			h.hosts = append(h.hosts, hostKey(u))
		}
	}
	return h
}

var errRetype = errors.New("The camera's address changed, so type the password again.")

// signIn puts the user name and password into u. typed wins, then what a
// pasted address carried, then the held password, which only ever goes to the
// host it was given for.
func signIn(u *url.URL, user, typed string, h held) (password string, err error) {
	own, hasOwn := "", false
	if u.User != nil {
		if user == "" {
			user = u.User.Username()
		}
		own, hasOwn = u.User.Password()
	}
	switch {
	case typed != "":
		password = typed
	case hasOwn:
		password = own
	case h.password != "":
		if len(h.hosts) > 0 && !slices.Contains(h.hosts, hostKey(u)) {
			return "", errRetype
		}
		password = h.password
	}
	switch {
	case strings.ContainsFunc(user+password, unicode.IsControl):
		return "", errors.New("The user name and password cannot hold line breaks or other hidden characters.")
	case strings.Contains(user, ":"):
		return "", errors.New("A user name cannot hold a colon.")
	}
	switch {
	case password != "":
		u.User = url.UserPassword(user, password)
	case user != "":
		u.User = url.UserPassword(user, "")
	default:
		u.User = nil
	}
	if u.User != nil && len(u.User.String()) > authMax {
		return "", errors.New("The user name and password are too long together for LiferCam's video reader. Set a shorter password on the camera.")
	}
	return password, nil
}

// plan turns the form into the pairs of addresses to look at, filling the
// draft. In each pair the usual small stream is first; an empty second address
// means there is only one.
func (s *Setup) plan(in web.CameraInput, prior *draft, d *draft) ([][2]string, error) {
	h := s.heldFor(prior, in.Original)
	// A password just typed is not tied to a host until it has been used.
	d.password, d.hosts = h.password, h.hosts
	if in.Password != "" {
		d.password, d.hosts = in.Password, nil
	}

	if in.Brand != brandOther {
		sets, ok := brandPaths[in.Brand]
		if !ok {
			return nil, errors.New("Choose a brand.")
		}
		host, err := hostPort(in.Address)
		if err != nil {
			return nil, err
		}
		d.address = host
		var out [][2]string
		var password string
		for _, pair := range sets {
			var p [2]string
			for i, pq := range pair {
				u := &url.URL{Scheme: "rtsp", Host: host, Path: pq.path, RawQuery: pq.query}
				if password, err = signIn(u, d.user, in.Password, h); err != nil {
					return nil, err
				}
				p[i] = u.String()
				d.hosts = []string{hostKey(u)}
			}
			out = append(out, p)
		}
		d.password = password
		return out, nil
	}

	// "Other": whole addresses. An empty box keeps an address that is not shown.
	var kept [2]string
	if prior != nil && prior.brand == brandOther {
		kept = [2]string{prior.smallFull, prior.largeFull}
	}
	if cam, ok := s.camera(in.Original); ok && in.Original != "" {
		kept = [2]string{cmp.Or(kept[0], cam.URL), cmp.Or(kept[1], cam.LargeURL)}
	}
	var pair [2]string
	var hosts []string
	password := ""
	for i, typed := range []string{in.SmallURL, in.LargeURL} {
		typed = strings.TrimSpace(typed)
		if typed == "" {
			if _, keep := shown(kept[i]); keep {
				typed = kept[i]
			}
		}
		if typed == "" {
			if i == 0 {
				return nil, errors.New("Paste the address of the stream to watch. It starts with rtsp://.")
			}
			continue
		}
		u, err := pastedAddress(typed)
		if err != nil {
			return nil, err
		}
		full := u.String()
		if d.user == "" && u.User != nil && strings.TrimSpace(in.User) == "" {
			d.user = u.User.Username()
		}
		p, err := signIn(u, strings.TrimSpace(in.User), in.Password, h)
		text, keep := shown(u.String())
		if i == 0 {
			d.smallFull, d.smallShown, d.keepSmall = full, text, keep
		} else {
			d.largeFull, d.largeShown, d.keepLarge = full, text, keep
		}
		if err != nil {
			return nil, err
		}
		password = cmp.Or(password, p)
		hosts = append(hosts, hostKey(u))
		pair[i] = u.String()
	}
	d.password, d.hosts = password, hosts
	return [][2]string{pair}, nil
}

// ---- testing ----

type looked struct {
	address string
	seen    capture.Seen
	err     error
}

// lookAt looks at every address at the same time.
func (s *Setup) lookAt(ctx context.Context, pair [2]string, transport string) []looked {
	var out []looked
	for _, a := range pair {
		if a != "" {
			out = append(out, looked{address: a})
		}
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].seen, out[i].err = s.o.Prober.Look(ctx, out[i].address, transport)
		}()
	}
	wg.Wait()
	return out
}

// worst picks the failure that says most about what to fix.
func worst(all []looked) capture.Failure {
	for _, f := range []capture.Failure{capture.FailureNoTool, capture.FailureRefusedLogin, capture.FailureNoStream,
		capture.FailureNoPicture, capture.FailureNoAnswer} {
		for _, l := range all {
			if l.err != nil && capture.FailureOf(l.err) == f {
				return f
			}
		}
	}
	return capture.FailureNoPicture
}

// advice says in plain words what went wrong and what to fix.
func advice(f capture.Failure, brand string) string {
	const rtsp = "RTSP is switched on in the camera's own settings"
	switch f {
	case capture.FailureRefusedLogin:
		text := "The camera refused the user name or password. Check both and test again. Some cameras lock for a while after several wrong tries."
		if brand == brandTapo {
			text += " Tapo needs the camera account made in the Tapo app, not the one you sign in to Tapo with."
		}
		return text
	case capture.FailureNoStream:
		if brand == brandOther {
			return "The camera has no stream at that address. Check the address, and that " + rtsp + "."
		}
		return "The camera has no stream at that address. Check that the brand is right, and that " + rtsp + "."
	case capture.FailureNoAnswer:
		return "The camera does not answer. Check the address, that the camera is on and on the same network as this box, and that " + rtsp + "."
	case capture.FailureNoTool:
		return "LiferCam cannot test cameras: ffmpeg is not installed on this box."
	}
	return "The camera answered but sent no picture. Check that " + rtsp + ", restart the camera and test again."
}

// Test looks at the camera and keeps the outcome as a draft.
func (s *Setup) Test(ctx context.Context, in web.CameraInput) string {
	prior := s.draftOf(in.Token)
	d := &draft{original: in.Original, name: in.Name, brand: in.Brand, address: strings.TrimSpace(in.Address),
		user: strings.TrimSpace(in.User)}
	if d.brand != brandOther {
		// Kept for a change of brand; a pasted address is never shown from here.
		d.smallShown, d.keepSmall = shown(in.SmallURL)
		d.largeShown, d.keepLarge = shown(in.LargeURL)
	}
	pairs, err := s.plan(in, prior, d)
	if err != nil {
		d.problem = err.Error()
		return s.keep(d, in.Token)
	}
	transport := "tcp"
	if cam, ok := s.camera(in.Original); ok && in.Original != "" {
		transport = cam.Transport
	}

	var all, good []looked
	asked := 0
	for _, pair := range pairs {
		all = s.lookAt(ctx, pair, transport)
		asked = len(all)
		for _, l := range all {
			if l.err == nil {
				good = append(good, l)
			}
		}
		if len(good) > 0 {
			break
		}
		// Another pair of paths will not help with these, and more wrong tries
		// can lock a camera.
		if f := worst(all); f == capture.FailureRefusedLogin || f == capture.FailureNoAnswer || f == capture.FailureNoTool {
			break
		}
	}
	if len(good) == 0 {
		f := worst(all)
		d.result = &web.TestResult{Failure: advice(f, d.brand)}
		s.o.Log.Info("a camera was tested and did not work", "why", (&capture.LookError{Failure: f}).Error())
		return s.keep(d, in.Token)
	}

	pixels := func(l looked) int { return l.seen.Width * l.seen.Height }
	slices.SortStableFunc(good, func(a, b looked) int { return cmp.Compare(pixels(a), pixels(b)) })
	small, large := good[0], good[len(good)-1]
	res := &web.TestResult{OK: true}
	stream := func(l looked, isLarge bool) web.StreamSeen {
		return web.StreamSeen{Large: isLarge, Width: l.seen.Width, Height: l.seen.Height, Codec: l.seen.Codec, FPS: l.seen.FPS}
	}
	d.url, d.largeURL = small.address, ""
	res.Streams = append(res.Streams, stream(small, false))
	if pixels(large) > pixels(small) {
		d.largeURL = large.address
		res.Streams = append(res.Streams, stream(large, true))
	}
	for _, l := range good {
		res.Audio = res.Audio || l.seen.Audio
	}
	switch {
	case len(good) > 1 && d.largeURL == "":
		res.Notes = append(res.Notes, "Both streams are the same size, so only one is used.")
	case asked > 1 && len(good) == 1 && d.brand == brandOther:
		for i, l := range all {
			if l.err != nil {
				which := [2]string{"The stream to watch", "The large stream"}[i]
				res.Notes = append(res.Notes, which+" did not work, so only the other is used. "+advice(capture.FailureOf(l.err), d.brand))
			}
		}
	case asked > 1 && len(good) == 1:
		res.Notes = append(res.Notes, "Only one stream answered, so LiferCam watches it and keeps pictures from it.")
	}
	if still, err := s.o.Prober.Still(ctx, d.url, transport); err == nil && len(still) > 0 {
		d.still, res.Still = still, true
	} else {
		res.Notes = append(res.Notes, "No still picture could be taken. You can add the camera and look at its visits.")
	}
	d.result = res
	s.o.Log.Info("a camera was tested and answered")
	return s.keep(d, in.Token)
}

// ---- saving ----

func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("Give the camera a name.")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsGraphic(r) }):
		return errors.New("A camera's name cannot hold line breaks or other hidden characters.")
	case utf8.RuneCountInString(name) > nameMax:
		return errors.New("A camera's name can be at most 40 characters.")
	}
	return nil
}

// sameAsTested says whether the form still says what was tested.
func sameAsTested(in web.CameraInput, d *draft) bool {
	if in.Original != d.original || in.Brand != d.brand || strings.TrimSpace(in.User) != d.user {
		return false
	}
	if in.Password != "" && in.Password != d.password {
		return false
	}
	if in.Brand == brandOther {
		return strings.TrimSpace(in.SmallURL) == d.smallShown && strings.TrimSpace(in.LargeURL) == d.largeShown
	}
	host, err := hostPort(in.Address)
	return err == nil && host == d.address
}

// Save adds or changes the camera that was tested.
func (s *Setup) Save(in web.CameraInput) (string, bool) {
	s.writer.Lock()
	defer s.writer.Unlock()
	d := s.draftOf(in.Token)

	// refuse keeps what was typed, and the test if it still stands.
	refuse := func(why string) (string, bool) {
		var n draft
		if d != nil {
			n = *d
		} else {
			n = draft{original: in.Original, brand: in.Brand, address: strings.TrimSpace(in.Address),
				user: strings.TrimSpace(in.User), password: in.Password}
		}
		n.name, n.problem = in.Name, why
		return s.keep(&n, in.Token), false
	}
	if d == nil {
		return refuse("That test is too old to use. Test the camera again.")
	}
	if d.result == nil || !d.result.OK || d.url == "" {
		return refuse("Test the camera first.")
	}
	if !sameAsTested(in, d) {
		// What was typed now is shown; the old test says nothing about it.
		n := *d
		n.name, n.brand, n.result, n.still, n.url, n.largeURL = in.Name, in.Brand, nil, nil, "", ""
		n.address, n.user = strings.TrimSpace(in.Address), strings.TrimSpace(in.User)
		n.password = cmp.Or(in.Password, d.password)
		if in.Password != "" && in.Password != d.password {
			n.hosts = nil
		}
		if in.Brand == brandOther {
			n.smallShown, _ = shown(in.SmallURL)
			n.largeShown, _ = shown(in.LargeURL)
		}
		n.problem = "Something changed after the test. Test the camera again."
		return s.keep(&n, in.Token), false
	}
	name := strings.TrimSpace(in.Name)
	if err := checkName(name); err != nil {
		return refuse(err.Error())
	}
	c, err := s.change(func(c *config.Config) error {
		at := -1
		if d.original != "" {
			if at = indexOf(c.Cameras, d.original); at < 0 {
				return errors.New("That camera is not in the settings any more.")
			}
		}
		for i, cam := range c.Cameras {
			if i != at && strings.EqualFold(cam.Name, name) {
				return errors.New("Another camera has that name. Choose a different one.")
			}
		}
		if slices.ContainsFunc(c.Mics, func(m config.Mic) bool { return strings.EqualFold(m.Name, name) }) {
			return errors.New("A microphone has that name. Choose a different one.")
		}
		cam := config.Camera{}
		if at >= 0 {
			cam = c.Cameras[at] // keeps what the page does not ask about
		}
		cam.Name, cam.Brand, cam.URL, cam.LargeURL = name, d.brand, d.url, d.largeURL
		if at >= 0 {
			c.Cameras[at] = cam
		} else {
			c.Cameras = append(c.Cameras, cam)
		}
		return nil
	})
	if err != nil {
		return refuse(err.Error())
	}
	s.mu.Lock()
	delete(s.drafts, in.Token)
	if s.only != "" && s.only == d.original {
		s.only = name
	}
	s.mu.Unlock()
	s.use(c)
	s.o.Log.Info("a camera was saved", "camera", name)
	s.o.Box.Apply(s.Cameras())
	return "", true
}
