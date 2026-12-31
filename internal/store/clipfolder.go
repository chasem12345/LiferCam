package store

// The clip folder: a place of the owner's choosing for video clips, such as
// another drive or a network share. It can be away at any time.
//
// Where each clip went is kept with it, in visits.clip_where: "" for the data
// folder's media folder, otherwise the clip folder as it was set when the clip
// was saved. So a change of the setting strands nothing, and no clip is moved.
// The pair (clip_file, clip_where) is turned into a place by clipDir alone.
//
// A drive that is not mounted often leaves an empty folder behind, which would
// take clips that the drive then hides. So a clip folder carries a small mark
// file, made when the folder is first used. A folder that the database holds
// clips for and that has no mark is taken to be away.
//
// A share that is down may not even answer with an error, so whatever must go
// on without it asks through answer, which gives up after a while.

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// ClipMark is the file that says a folder is the clip folder itself and not
// the empty place where it would be mounted.
const ClipMark = ".lifercam-clips"

// ErrClipFolder means a clip is in a folder that cannot be reached now.
var ErrClipFolder = errors.New("the folder a clip is in cannot be reached")

// How long a clip folder is waited for: to take a clip, and to say that it is
// there. Tests shorten them.
var (
	clipPutWait  = time.Minute
	clipLookWait = 10 * time.Second
	beforePut    = func() {} // a test makes the folder hang here
)

var errNoAnswer = errors.New("the folder does not answer")

// answer runs f, which touches the clip folder dir, and waits no longer than
// wait for it. While an earlier f is still stuck on dir no other is started,
// so that a dead share does not gather them up.
func (s *Store) answer(dir string, wait time.Duration, f func() error) error {
	s.clipMu.Lock()
	stuck := s.stuck[dir]
	s.clipMu.Unlock()
	if stuck {
		return errNoAnswer
	}
	done := make(chan error, 1)
	go func() {
		err := f()
		s.clipMu.Lock()
		defer s.clipMu.Unlock()
		delete(s.stuck, dir)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(wait):
	}
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	select {
	case err := <-done:
		return err
	default:
	}
	if s.stuck == nil {
		s.stuck = map[string]bool{}
	}
	s.stuck[dir] = true
	return errNoAnswer
}

// SetLog sets where the store says that a clip folder is away or back.
func (s *Store) SetLog(log *slog.Logger) {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	s.log = log
}

// SetClipFolder sets where new clips go: a whole path, or "" for the data
// folder. Clips already saved stay where they are.
func (s *Store) SetClipFolder(dir string) {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	s.clipFolder = dir
}

// ClipFolder is where new clips go, "" for the data folder.
func (s *Store) ClipFolder() string {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	return s.clipFolder
}

// clipDir is the folder a clip_file of the given clip_where is relative to.
func (s *Store) clipDir(where string) string {
	if where == "" {
		return s.MediaDir()
	}
	return where
}

// hasClipsIn says whether any clip is recorded as being in the folder. When
// the database cannot say, it is taken that one is.
func (s *Store) hasClipsIn(dir string) bool {
	var n int
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM visits WHERE clip_where=? AND clip_file<>'')`, dir).Scan(&n)
	return err != nil || n != 0
}

func isDir(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("the folder is not there: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is a file, not a folder", dir)
	}
	return nil
}

var errNoMark = errors.New("the folder has no " + ClipMark + " file, though clips were saved in it: is the drive or share mounted?")

// ClipFolderThere says whether the clips recorded in dir can be reached: the
// folder is there and has its mark.
func ClipFolderThere(dir string) error {
	if err := isDir(dir); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ClipMark)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errNoMark
		}
		return err
	}
	return nil
}

// readyClipFolder sees that dir can take a clip, and marks it when it is new.
func (s *Store) readyClipFolder(dir string) error {
	err := ClipFolderThere(dir)
	if errors.Is(err, errNoMark) && !s.hasClipsIn(dir) {
		return os.WriteFile(filepath.Join(dir, ClipMark), []byte("LiferCam keeps video clips here. Leave this file in place.\n"), 0o644)
	}
	return err
}

// CheckClipFolder is what saving the setting asks: dir is a whole path to a
// folder that is there and can be written. The error is a plain sentence.
func (s *Store) CheckClipFolder(dir string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("Write the folder's whole path, starting with /.")
	}
	dir = filepath.Clean(dir)
	err := s.answer(dir, clipLookWait, func() error { return s.tryClipFolder(dir) })
	if errors.Is(err, errNoAnswer) {
		return errors.New("That folder does not answer. See that the drive or share can be reached.")
	}
	return err
}

func (s *Store) tryClipFolder(dir string) error {
	st, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("That folder is not there. Make it, and mount the drive or share, then save again.")
	case err != nil:
		return errors.New("LiferCam cannot look at that folder. See that the drive or share is mounted and that LiferCam may open it.")
	case !st.IsDir():
		return errors.New("That is a file, not a folder.")
	}
	cannot := errors.New("LiferCam cannot write in that folder. See who it belongs to and that it is not read-only.")
	f, err := os.CreateTemp(dir, ".lifercam-try-*")
	if err != nil {
		return cannot
	}
	_, werr := f.WriteString("x")
	cerr := f.Close()
	if err := os.Remove(f.Name()); err != nil || werr != nil || cerr != nil {
		return cannot
	}
	if err := s.readyClipFolder(dir); err != nil {
		if errors.Is(err, errNoMark) {
			return errors.New("Earlier clips were saved in that folder, but its " + ClipMark + " file is not there. See that the drive or share is mounted.")
		}
		return cannot
	}
	return nil
}

// folderDown says once, until it is back, that a clip folder cannot be used.
func (s *Store) folderDown(dir string, err error) {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	if s.down[dir] {
		return
	}
	if s.down == nil {
		s.down = map[string]bool{}
	}
	s.down[dir] = true
	s.logger().Warn("the clip folder cannot be used; new clips are kept with the pictures until it can", "folder", dir, "error", err)
}

func (s *Store) folderUp(dir string) {
	s.clipMu.Lock()
	defer s.clipMu.Unlock()
	if !s.down[dir] {
		return
	}
	delete(s.down, dir)
	s.logger().Info("the clip folder can be used again", "folder", dir)
}

// logger is called with clipMu held.
func (s *Store) logger() *slog.Logger {
	if s.log != nil {
		return s.log
	}
	return slog.Default()
}

// putClip moves the clip at src into the clip folder dir as rel. The folder
// itself is never made: only the run's and the camera's folders inside it. src
// is left in place unless the clip is safely there, also when the folder does
// not answer.
func (s *Store) putClip(dir, rel, src string) (int64, error) {
	const waiting, there, givenUp = 0, 1, 2
	var state atomic.Int32
	var size int64
	dst := filepath.Join(dir, filepath.FromSlash(rel))
	err := s.answer(dir, clipPutWait, func() error {
		// A lock of its own: a slow share must not hold up the pictures.
		s.clipFolders.RLock()
		defer s.clipFolders.RUnlock()
		beforePut()
		if err := s.readyClipFolder(dir); err != nil {
			return err
		}
		at := dir
		for _, part := range strings.Split(path.Dir(rel), "/") {
			at = filepath.Join(at, part)
			if err := os.Mkdir(at, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
		n, err := copyFile(src, dst)
		if err != nil {
			return err
		}
		size = n
		if !state.CompareAndSwap(waiting, there) {
			os.Remove(dst) // too late: the clip is with the pictures
		}
		return nil
	})
	// It may have arrived just as the wait ran out.
	if err != nil && state.CompareAndSwap(waiting, givenUp) {
		return 0, err
	}
	os.Remove(src)
	return size, nil
}

// ClipPlace is the clip_where of the clip recorded as rel; ok is false when no
// visit has that clip.
func (s *Store) ClipPlace(rel string) (where string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT clip_where FROM visits WHERE clip_file=? LIMIT 1`, rel).Scan(&where)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return where, err == nil, err
}

// OpenAwayClip opens a clip that is in a clip folder. Only a clip the database
// knows can be opened, and never anything outside that folder.
func (s *Store) OpenAwayClip(where, rel string) (*os.File, error) {
	if where == "" || !picturePath(rel) || !strings.HasSuffix(rel, ".mp4") {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(where)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(rel))
}
