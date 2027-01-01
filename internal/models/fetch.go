package models

// Fetching. Each download is written to one partial file in the models folder,
// and a connection that breaks or crawls is replaced by one that goes on from
// there. The finished part is checked, unpacked to temporary files, and those
// are renamed into place only when every file of the fetch has checked out. A
// fetch that fails leaves the folder's files as they were; a part stays behind
// for the next try.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// tempPrefix names the files being written; old ones are leftovers of a fetch
// that was killed or gave up.
const (
	tempPrefix = ".fetch-"
	tempOld    = 6 * time.Hour
)

// Fetcher fetches model files.
type Fetcher struct {
	Dir      string
	Manifest *Manifest
	// UserAgent names the program to the servers, and nothing else.
	UserAgent string
	// ReleaseURL, when set, is a folder holding the release's files, used in
	// place of the manifest's addresses (a fork, a mirror, a test).
	ReleaseURL string
	// UpstreamURL, when set, is used for the bird finder in place of its
	// publisher's address.
	UpstreamURL string
	Log         *slog.Logger

	// Client, Retries, Stall, Limit, Slow and Window have usual values when zero.
	// Retries are the waits before each further try after one that brought
	// nothing; Stall is how long a connection may bring nothing, and Limit how
	// long one download may take in all. A connection that brings fewer than
	// Slow bytes in a Window is replaced by a new one.
	Client       *http.Client
	Retries      []time.Duration
	Stall, Limit time.Duration
	Slow         int64
	Window       time.Duration

	mu    sync.Mutex
	done  int64 // bytes of the downloads finished
	now   int64 // bytes of the one going on
	total int64
}

// Progress is how many bytes of the fetch going on have arrived, of how many.
func (f *Fetcher) Progress() (done, total int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.done + f.now, f.total
}

// Address is where a download is fetched from.
func (f *Fetcher) Address(d Download) string {
	switch {
	case d.From == FromRelease && f.ReleaseURL != "":
		return strings.TrimRight(f.ReleaseURL, "/") + "/" + d.Name
	case d.From == FromUpstream && f.UpstreamURL != "":
		return f.UpstreamURL
	}
	return d.URL
}

// permanent is an error another try would not change.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

// staged is a file that has checked out and waits to be renamed into place.
type staged struct {
	temp string
	file File
}

// Fetch downloads what is needed to have the files in want, which are all
// files of the manifest. A tar brings its other files too; those already there
// and matching are left alone. A needed file that is there but differs is kept
// beside the new one, with ".old" on its name.
func (f *Fetcher) Fetch(ctx context.Context, want []File) (err error) {
	if len(want) == 0 {
		return nil
	}
	log := f.Log
	if log == nil {
		log = slog.Default()
	}
	var downloads []Download
	var total int64
	for _, d := range f.Manifest.Downloads {
		if slices.ContainsFunc(want, func(w File) bool { return w.Download == d.Name }) {
			downloads = append(downloads, d)
			total += d.Bytes
		}
	}
	f.mu.Lock()
	f.done, f.now, f.total = 0, 0, total
	f.mu.Unlock()
	// Said before anything is downloaded, not after hundreds of megabytes.
	if err := f.writable(); err != nil {
		return err
	}
	f.sweep()

	var ready []staged
	defer func() {
		for _, s := range ready {
			os.Remove(s.temp) // those renamed are gone already
		}
	}()
	for _, d := range downloads {
		log.Info("downloading model files", "file", d.Name, "megabytes", (d.Bytes+500_000)/1_000_000, "from", hostOf(f.Address(d)))
		got, err := f.download(ctx, d, log)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%s could not be downloaded: %w", d.Name, err)
		}
		ready = append(ready, got...)
		f.mu.Lock()
		f.done, f.now = f.done+d.Bytes, 0
		f.mu.Unlock()
	}

	// Everything has checked out. Only now is the folder changed.
	for _, s := range ready {
		dest := at(f.Dir, s.file)
		if matches(dest, s.file) {
			continue
		}
		if st, err := os.Stat(dest); err == nil && st.Mode().IsRegular() && s.file.Needed {
			if err := os.Rename(dest, dest+".old"); err != nil {
				return fmt.Errorf("the old %s cannot be moved aside: %w", s.file.Path, err)
			}
			log.Warn("a model file differed from this version's and was replaced; the old one is kept", "file", s.file.Path, "old", s.file.Path+".old")
		}
		if err := os.Rename(s.temp, dest); err != nil {
			return fmt.Errorf("%s cannot be put in place: %w", s.file.Path, err)
		}
	}
	log.Info("model files are in place", "folder", f.Dir)
	return nil
}

// writable makes the folder when it is not there and tries writing in it.
func (f *Fetcher) writable() error {
	err := os.MkdirAll(f.Dir, 0o755)
	if err == nil {
		var t *os.File
		if t, err = os.CreateTemp(f.Dir, tempPrefix+"*"); err == nil {
			t.Close()
			os.Remove(t.Name())
			return nil
		}
	}
	return fmt.Errorf("the models folder %s cannot be written to by this program (is it mounted read-only, or does it belong to another user?): %w", f.Dir, err)
}

// sweep removes what a fetch that was killed left behind.
func (f *Fetcher) sweep() {
	folders := map[string]bool{f.Dir: true}
	for _, file := range f.Manifest.Files {
		folders[filepath.Dir(at(f.Dir, file))] = true
	}
	for dir := range folders {
		left, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*"))
		for _, p := range left {
			if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > tempOld {
				os.Remove(p)
			}
		}
	}
}

// hostOf is the server part of an address, for the log: an address given by
// hand may carry a token.
func hostOf(address string) string {
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return "?"
	}
	return req.URL.Host
}

func usualClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 20 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 20 * time.Second
	t.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Transport: t} // follows redirects
}

// slow ends a connection that crawls. It is not a failure.
type slow struct{ kbs int64 }

func (s slow) Error() string { return fmt.Sprintf("the download was slow (%d KB/s)", s.kbs) }

// misfit is an answer that does not go on from where the part ends.
type misfit struct{ error }

// download brings one download into its part file, over as many connections as
// it takes, then checks it and unpacks it. What it returns has checked out; when
// it returns an error it leaves no unpacked file behind.
func (f *Fetcher) download(ctx context.Context, d Download, log *slog.Logger) (out []staged, err error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 3 * time.Hour
	}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("it was not finished after %s", limit))
	defer cancel()
	retries := f.Retries
	if retries == nil {
		retries = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}
	}

	name := filepath.Join(f.Dir, tempPrefix+d.Name+".part")
	part, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	used := false // the part has served, or is of no use
	var have int64
	defer func() {
		part.Close()
		if used || have == 0 {
			os.Remove(name)
		}
	}()
	st, err := part.Stat()
	if err != nil {
		return nil, err
	}
	have = st.Size()
	// restart empties the part.
	restart := func() error {
		have = 0
		f.arrived(0)
		return part.Truncate(0)
	}
	if have > d.Bytes {
		if err := restart(); err != nil {
			return nil, err
		}
	}
	f.arrived(have)

	// best is the most the part has held: a try that gets no further than that
	// has brought nothing new.
	best, failed, wrong, noRange := have, 0, 0, false
	for {
		if have >= d.Bytes {
			right, err := checksOut(part, have, d)
			if err != nil {
				return nil, err
			}
			if right {
				break
			}
			if err := restart(); err != nil {
				return nil, err
			}
			if wrong++; wrong > 1 {
				return nil, errors.New("what arrived is not the file this version of LiferCam expects (size or checksum differ)")
			}
			// It may have been a part left by another version.
			log.Warn("a download did not check out; it is started once more", "file", d.Name)
			best = 0
			continue
		}

		now, ignored, err := f.connect(ctx, d, part, have, !noRange)
		have = now
		// A server that cannot go on from the middle would lose everything by
		// being reconnected, so it is not, however slow.
		noRange = noRange || ignored
		progressed := have > best
		best = max(best, have)
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		var p permanent
		var s slow
		var m misfit
		switch {
		case errors.As(err, &p):
			return nil, err
		case errors.As(err, &s):
			log.Info("a download was slow; reconnecting and continuing", "file", d.Name, "KB/s", s.kbs)
			if progressed {
				failed = 0
			}
			continue
		case errors.As(err, &m):
			if err := restart(); err != nil {
				return nil, err
			}
			progressed = false
		}
		if progressed {
			failed = 0
			log.Warn("a download broke off; continuing from where it was", "file", d.Name, "error", err)
			continue
		}
		if failed >= len(retries) {
			return nil, err
		}
		log.Warn("a download failed; it will be tried again", "file", d.Name, "in", retries[failed], "error", err)
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(retries[failed]):
		}
		failed++
	}

	out, err = f.open(d, io.NewSectionReader(part, 0, have))
	if err != nil {
		for _, s := range out {
			os.Remove(s.temp)
		}
		// A full disk or a folder that cannot be written leaves the part, which
		// is good. Anything else is wrong in the download itself.
		var disk *fs.PathError
		used = !errors.As(err, &disk)
		return nil, err
	}
	used = true
	return out, nil
}

// arrived says how much of the download going on is there.
func (f *Fetcher) arrived(n int64) {
	f.mu.Lock()
	f.now = n
	f.mu.Unlock()
}

// checksOut says whether the finished part is the download.
func checksOut(part *os.File, size int64, d Download) (bool, error) {
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(part, 0, size)); err != nil {
		return false, err
	}
	return size == d.Bytes && hex.EncodeToString(h.Sum(nil)) == d.SHA256, nil
}

// connect is one connection's worth of a download: it asks for what follows the
// first have bytes and writes what comes into the part. It returns how much the
// part then holds, and whether the server ignored the asking and began at 0. No
// error means all of it is there. With dropSlow, a crawling connection is ended.
func (f *Fetcher) connect(ctx context.Context, d Download, part *os.File, have int64, dropSlow bool) (now int64, ignored bool, err error) {
	stall, window, least := f.Stall, f.Window, f.Slow
	if stall <= 0 {
		stall = time.Minute
	}
	if window <= 0 {
		window = 20 * time.Second
	}
	if least <= 0 {
		least = 5 << 20 // about 256 KB/s over 20 s
	}
	now = have
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	quiet := time.AfterFunc(stall, func() { stop(fmt.Errorf("nothing arrived for %s", stall)) })
	defer quiet.Stop()
	defer func() {
		var p permanent
		if err == nil || errors.As(err, &p) {
			return
		}
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			err = cause
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.Address(d), nil)
	if err != nil {
		return now, false, permanent{errors.New("the address is not usable")}
	}
	req.Header.Set("User-Agent", f.UserAgent)
	// The part holds the file's own bytes, never a compressed form of them.
	req.Header.Set("Accept-Encoding", "identity")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	client := f.Client
	if client == nil {
		// A new one each time: the old one may keep the slow connection and
		// hand it out again.
		client = usualClient()
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return now, false, err
	}
	defer resp.Body.Close()
	c := resp.StatusCode
	answered := fmt.Errorf("the server %s answered %d %s", hostOf(f.Address(d)), c, http.StatusText(c))
	switch {
	case c == http.StatusOK:
		if have > 0 {
			if err := part.Truncate(0); err != nil {
				return now, false, permanent{err}
			}
			now, ignored = 0, true
			f.arrived(0)
		}
	case c == http.StatusPartialContent && have > 0:
		var from, to, size int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &size); err != nil || from != have || size != d.Bytes {
			return now, false, misfit{fmt.Errorf("the server %s did not continue the download from where it was", hostOf(f.Address(d)))}
		}
	case c == http.StatusRequestedRangeNotSatisfiable:
		return now, false, misfit{answered}
	case c >= 400 && c < 500 && c != http.StatusRequestTimeout && c != http.StatusTooManyRequests:
		return now, false, permanent{answered}
	default:
		return now, false, answered
	}

	var got atomic.Int64
	if dropSlow {
		done := make(chan struct{})
		defer close(done)
		go func() {
			t := time.NewTicker(window)
			defer t.Stop()
			var last int64
			for {
				select {
				case <-done:
					return
				case <-t.C:
				}
				// One that has brought nothing at all is left to Stall.
				n := got.Load()
				if n > 0 && n-last < least {
					stop(slow{int64(float64(n-last) / window.Seconds() / 1000)})
					return
				}
				last = n
			}
		}()
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		// One byte too many is kept, to show that the file is not the one.
		if n = int(min(int64(n), d.Bytes+1-now)); n > 0 {
			quiet.Reset(stall)
			if _, err := part.WriteAt(buf[:n], now); err != nil {
				return now, ignored, permanent{err} // a full disk
			}
			now += int64(n)
			got.Add(int64(n))
			f.arrived(min(now, d.Bytes))
		}
		switch {
		case now >= d.Bytes && (now > d.Bytes || rerr != nil):
			return now, ignored, nil
		case rerr == io.EOF:
			return now, ignored, fmt.Errorf("the download stopped after %d of %d bytes", now, d.Bytes)
		case rerr != nil:
			return now, ignored, rerr
		}
	}
}

// open stages the files that are in a download that has checked out.
func (f *Fetcher) open(d Download, r io.Reader) (out []staged, err error) {
	var files []File
	for _, file := range f.Manifest.Files {
		if file.Download == d.Name {
			files = append(files, file)
		}
	}
	if d.Kind == Plain {
		s, err := f.stage(r, files[0])
		if s.temp != "" {
			out = append(out, s)
		}
		return out, err
	}
	if d.Kind == TarGz {
		z, err := gzip.NewReader(r)
		if err != nil {
			return nil, err
		}
		r = z
	}
	err = f.unpack(tar.NewReader(r), files, &out)
	return out, err
}

// unpack stages every file of files out of the tar. Anything else in it, a
// link, a folder or a name that leads elsewhere, refuses the whole tar: only
// the manifest's own paths are ever written.
func (f *Fetcher) unpack(tr *tar.Reader, files []File, out *[]staged) error {
	left := map[string]File{}
	for _, file := range files {
		left[file.Path] = file
	}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("the tar is damaged: %w", err)
		}
		file, ok := left[h.Name]
		if !ok {
			return fmt.Errorf("the tar holds %q, which is not one of its files", h.Name)
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("the tar holds %q as a link or a special file", h.Name)
		}
		delete(left, h.Name)
		s, err := f.stage(tr, file)
		if s.temp != "" {
			*out = append(*out, s)
		}
		if err != nil {
			return err
		}
	}
	for name := range left {
		return fmt.Errorf("the tar does not hold %s", name)
	}
	return nil
}

// stage writes r to a temporary file beside where file will go, and checks it.
// The temporary file is named in what is returned also on error, to be removed.
func (f *Fetcher) stage(r io.Reader, file File) (staged, error) {
	dir := filepath.Dir(at(f.Dir, file))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return staged{}, err
	}
	t, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return staged{}, err
	}
	s := staged{temp: t.Name(), file: file}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(t, h), io.LimitReader(r, file.Bytes+1))
	if err == nil {
		// Readable by the owner of the folder, as a copy by hand would be.
		t.Chmod(0o644) //nolint:errcheck // not every share has modes
		err = t.Sync()
	}
	if cerr := t.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return s, err
	}
	if n != file.Bytes || hex.EncodeToString(h.Sum(nil)) != file.SHA256 {
		return s, fmt.Errorf("%s is not the file this version of LiferCam expects (size or checksum differ)", file.Path)
	}
	return s, nil
}
