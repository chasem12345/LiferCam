package models

// Fetching. Everything is written to temporary files in the folder it will be
// in, checked as it arrives, and renamed into place only when every file of the
// fetch has checked out. A download that fails leaves the folder as it was.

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
	"time"
)

// tempPattern names the files being written; old ones are leftovers of a fetch
// that was killed.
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

	// Client, Retries, Stall and Limit have usual values when zero. Retries are
	// the waits before each further try; Stall is how long a download may bring
	// nothing, and Limit how long one try may take in all.
	Client       *http.Client
	Retries      []time.Duration
	Stall, Limit time.Duration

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
	retries := f.Retries
	if retries == nil {
		retries = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}
	}
	for _, d := range downloads {
		log.Info("downloading model files", "file", d.Name, "megabytes", (d.Bytes+500_000)/1_000_000, "from", hostOf(f.Address(d)))
		for try := 0; ; try++ {
			got, err := f.one(ctx, d)
			if err == nil {
				ready = append(ready, got...)
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var p permanent
			if errors.As(err, &p) || try >= len(retries) {
				return fmt.Errorf("%s could not be downloaded: %w", d.Name, err)
			}
			log.Warn("a download failed; it will be tried again", "file", d.Name, "in", retries[try], "error", err)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retries[try]):
			}
		}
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

// one is one try at one download. What it returns has checked out; when it
// returns an error it leaves no file behind.
func (f *Fetcher) one(ctx context.Context, d Download) (out []staged, err error) {
	stall, limit := f.Stall, f.Limit
	if stall <= 0 {
		stall = time.Minute
	}
	if limit <= 0 {
		limit = 3 * time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	quiet := time.AfterFunc(stall, func() { stop(fmt.Errorf("nothing arrived for %s", stall)) })
	defer quiet.Stop()
	defer func() {
		if err == nil {
			return
		}
		for _, s := range out {
			os.Remove(s.temp)
		}
		out = nil
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			err = cause
		}
	}()

	f.mu.Lock()
	f.now = 0
	f.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.Address(d), nil)
	if err != nil {
		return nil, permanent{errors.New("the address is not usable")}
	}
	req.Header.Set("User-Agent", f.UserAgent)
	client := f.Client
	if client == nil {
		client = usualClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("the server %s answered %d %s", hostOf(f.Address(d)), resp.StatusCode, http.StatusText(resp.StatusCode))
		if c := resp.StatusCode; c >= 400 && c < 500 && c != http.StatusRequestTimeout && c != http.StatusTooManyRequests {
			return nil, permanent{err}
		}
		return nil, err
	}

	whole := sha256.New()
	body := &counted{r: io.TeeReader(io.LimitReader(resp.Body, d.Bytes+1), whole), got: func(n int) {
		quiet.Reset(stall)
		f.mu.Lock()
		f.now += int64(n)
		f.mu.Unlock()
	}}
	var files []File
	for _, file := range f.Manifest.Files {
		if file.Download == d.Name {
			files = append(files, file)
		}
	}
	// A wrong or damaged download shows itself as a bad tar as often as a bad
	// checksum, so the body is read to the end and judged first.
	unpacked := func() error {
		if d.Kind == Plain {
			s, err := f.stage(body, files[0])
			if s.temp != "" {
				out = append(out, s)
			}
			return err
		}
		var r io.Reader = body
		if d.Kind == TarGz {
			z, err := gzip.NewReader(body)
			if err != nil {
				return err
			}
			r = z
		}
		return f.unpack(tar.NewReader(r), files, &out)
	}()
	var disk *fs.PathError
	if errors.As(unpacked, &disk) {
		return out, permanent{unpacked} // a full disk, a folder that cannot be written
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return out, err
	}
	switch {
	case body.n < d.Bytes:
		return out, fmt.Errorf("the download stopped after %d of %d bytes", body.n, d.Bytes)
	case body.n > d.Bytes || hex.EncodeToString(whole.Sum(nil)) != d.SHA256:
		return out, errors.New("what arrived is not the file this version of LiferCam expects (size or checksum differ)")
	case unpacked != nil:
		return out, unpacked
	}
	return out, nil
}

type counted struct {
	r   io.Reader
	n   int64
	got func(int)
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	c.got(n)
	return n, err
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
