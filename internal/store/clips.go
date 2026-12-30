package store

// Video clips of visits: where each one is, and clearing them. A visit keeps
// its clip's path (in the picture folder, with forward slashes) and size. The
// recordings of heard birds (sound.go) are cleared here too, by the same age
// and in the same room.

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// addedColumns are the columns a database from an earlier version lacks. SQLite
// has no "ADD COLUMN IF NOT EXISTS", so the table is asked first.
var addedColumns = []struct{ table, name, kind string }{
	{"visits", "clip_file", "TEXT NOT NULL DEFAULT ''"},
	{"visits", "clip_bytes", "INTEGER NOT NULL DEFAULT 0"},
	// Sounds of heard birds (sound.go).
	{"heard", "sound_file", "TEXT NOT NULL DEFAULT ''"},
	{"heard", "sound_bytes", "INTEGER NOT NULL DEFAULT 0"},
	{"heard", "not_bird_ms", "INTEGER NOT NULL DEFAULT 0"}, // when the owner took it out, 0 when not
	{"heard", "held", "INTEGER NOT NULL DEFAULT 0"},        // 1: heard once and unlikely, not counted (heard.go)
	{"visits", "area", "TEXT NOT NULL DEFAULT ''"},
}

func addColumns(db *sql.DB) error {
	has := func(table, name string) (bool, error) {
		var n int
		err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, name).Scan(&n)
		return n > 0, err
	}
	for _, c := range addedColumns {
		ok, err := has(c.table, c.name)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.name + ` ` + c.kind); err != nil {
			// Another program opening the same database may have just added it.
			if ok, _ := has(c.table, c.name); !ok {
				return err
			}
		}
	}
	return nil
}

// SaveClip moves the clip file at src into the picture folder and records it
// for the visit, returning its path there. ErrNoVisit means there is no such
// visit (src is then left where it is).
func (s *Store) SaveClip(run, visitID, src string) (string, error) {
	var camera string
	err := s.db.QueryRow(`SELECT camera FROM visits WHERE run=? AND id=?`, run, visitID).Scan(&camera)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoVisit
	}
	if err != nil {
		return "", err
	}
	rel := path.Join(FolderName(run), FolderName(camera), "clip-"+FolderName(visitID)+".mp4")
	size, err := s.takeFile(src, filepath.Join(s.MediaDir(), filepath.FromSlash(rel)))
	if err != nil {
		return "", fmt.Errorf("the clip could not be kept: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE visits SET clip_file=?, clip_bytes=? WHERE run=? AND id=?`, rel, size, run, visitID)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = ErrNoVisit
		}
	}
	if err != nil {
		os.Remove(filepath.Join(s.MediaDir(), filepath.FromSlash(rel)))
		return "", err
	}
	return rel, nil
}

// takeFile moves src to dst, copying when they are on different disks, so that
// dst is never there half written. It returns the file's size.
func (s *Store) takeFile(src, dst string) (int64, error) {
	// Not while empty folders are being removed.
	s.folders.RLock()
	defer s.folders.RUnlock()
	st, err := os.Stat(src)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	if os.Rename(src, dst) == nil {
		return st.Size(), nil
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	part := dst + ".part"
	out, err := os.Create(part)
	if err != nil {
		return 0, err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.Remove(part)
		return 0, err
	}
	return st.Size(), nil
}

// ClipBytes is the room the clips of every run take, the sounds of heard birds
// with their pictures included.
func (s *Store) ClipBytes() (int64, error) {
	clips, sounds, err := s.ClipAndSoundBytes()
	return clips + sounds, err
}

// ClipAndSoundBytes is ClipBytes in its two parts: the video clips, and the
// sounds of heard birds.
func (s *Store) ClipAndSoundBytes() (clips, sounds int64, err error) {
	err = s.db.QueryRow(`SELECT (SELECT COALESCE(SUM(clip_bytes),0) FROM visits WHERE clip_file<>''),
		(SELECT COALESCE(SUM(sound_bytes),0) FROM heard WHERE sound_file<>'')`).Scan(&clips, &sounds)
	return clips, sounds, err
}

// ClearedClips is what ClearClips removed: the clips that were too old, and
// those that went to make room.
type ClearedClips struct {
	Old, Over           int
	OldBytes, OverBytes int64
	// KeptOver says the clips that are never removed take more than the room
	// allowed by themselves.
	KeptOver bool
}

type clip struct {
	run, id, file     string
	bytes, start, end int64
	heard             int64 // the row of a heard bird's recording, 0 for a video
	keep              bool  // a recording that is its species' first or newest: never removed
}

// clipRef is the visit of a video clip. A recording has none, and gets a name
// no visit has: what protects a recording is its own keep mark.
func clipRef(c clip) VisitRef {
	if c.heard != 0 {
		return VisitRef{Run: "heard", ID: strconv.FormatInt(c.heard, 10)}
	}
	return VisitRef{Run: c.run, ID: c.id}
}

// clipBatch is how many clips are removed while the writers wait.
const clipBatch = 100

func (s *Store) clipsWhere(where string, args ...any) ([]clip, error) {
	rows, err := s.db.Query(`SELECT v.run, v.id, v.clip_file, v.clip_bytes, v.start_ms, v.end_ms FROM visits v
		WHERE v.clip_file<>'' AND v.run IN `+liveRuns+` AND `+where+` ORDER BY v.start_ms, v.run, v.id`, args...)
	if err != nil {
		return nil, err
	}
	var clips []clip
	for rows.Next() {
		var c clip
		if err := rows.Scan(&c.run, &c.id, &c.file, &c.bytes, &c.start, &c.end); err != nil {
			rows.Close()
			return nil, err
		}
		clips = append(clips, c)
	}
	return clips, errors.Join(rows.Err(), rows.Close())
}

// clipRemover deletes clips and remembers what could not be deleted and which
// folders to tidy.
type clipRemover struct {
	s       *Store
	root    *os.Root
	folders []string
	left    int
	why     error
}

func (s *Store) clipRemover() (*clipRemover, error) {
	root, err := os.OpenRoot(s.MediaDir())
	if err != nil {
		return nil, fmt.Errorf("the picture folder cannot be opened: %w", err)
	}
	return &clipRemover{s: s, root: root}, nil
}

func (r *clipRemover) close() {
	r.s.removeEmptyFolders(r.root, r.folders)
	r.root.Close()
}

func (r *clipRemover) err() error {
	if r.left > 0 {
		return fmt.Errorf("%d clips could not be cleared: %w", r.left, r.why)
	}
	return nil
}

// remove deletes one clip. The caller holds the writers' lock.
func (r *clipRemover) remove(c clip) (bool, error) {
	// Only a clip: a damaged row must not take a picture with it.
	ext, files := ".mp4", []string{c.file}
	if c.heard != 0 {
		ext, files = ".m4a", append(files, SoundPicture(c.file))
	}
	if !strings.HasSuffix(c.file, ext) {
		r.left, r.why = r.left+1, errors.New("a clip's path does not name a clip")
		return false, nil
	}
	for _, f := range files {
		if _, err := removePicture(r.root, f); err != nil {
			r.left, r.why = r.left+1, err
			return false, nil
		}
	}
	var err error
	if c.heard != 0 {
		_, err = r.s.db.Exec(`UPDATE heard SET sound_file='', sound_bytes=0 WHERE rowid=?`, c.heard)
	} else {
		_, err = r.s.db.Exec(`UPDATE visits SET clip_file='', clip_bytes=0 WHERE run=? AND id=?`, c.run, c.id)
	}
	if err != nil {
		return false, err
	}
	if dir := path.Dir(c.file); !slices.Contains(r.folders, dir) {
		r.folders = append(r.folders, dir)
	}
	return true, nil
}

// ClearClips deletes the clips of live runs whose visit ended before the time
// given (a zero time: none for their age), and then, while the clips left take
// more than maxBytes (0: no limit), the oldest ones. The recordings of heard
// birds are clips too, by the age of the run of sound. The clips of visits kept
// for good and of each species' first and newest counted visit, and the first
// and newest recording of each heard species, are never deleted, though they
// count towards the room. The visit and its pictures, and
// the row of a heard bird, stay. It never touches a replay's files or a path that leads out of the
// picture folder; a clip that cannot be deleted is left as it is and the error
// says how many were.
func (s *Store) ClearClips(ctx context.Context, before time.Time, maxBytes int64) (ClearedClips, error) {
	var total ClearedClips
	r, err := s.clipRemover()
	if err != nil {
		return total, err
	}
	defer r.close()
	clips, err := s.clipsWhere(`1`)
	if err != nil {
		return total, err
	}
	sounds, err := s.soundClips()
	if err != nil {
		return total, err
	}
	// Oldest first, the two kinds together.
	clips = append(clips, sounds...)
	slices.SortStableFunc(clips, func(a, b clip) int { return cmp.Compare(a.start, b.start) })
	var used int64
	var old []clip
	for _, c := range clips {
		used += c.bytes
		if !before.IsZero() && c.end < ms(before) {
			old = append(old, c)
		}
	}
	var p protected
	tried := map[VisitRef]bool{}
	// pass removes, a batch at a time, the clips of list that are not
	// protected, for as long as more says so.
	pass := func(list []clip, more func() bool, n *int, bytes *int64) error {
		for chunk := range slices.Chunk(list, clipBatch) {
			if !more() {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			err := func() error {
				s.mu.Lock()
				defer s.mu.Unlock()
				untried := slices.DeleteFunc(slices.Clone(chunk), func(c clip) bool { return c.keep || tried[clipRef(c)] })
				free, err := filter(s, &p, untried, clipRef)
				if err != nil {
					return err
				}
				for _, c := range free {
					if !more() {
						break
					}
					tried[clipRef(c)] = true
					ok, err := r.remove(c)
					if err != nil {
						return err
					}
					if ok {
						used -= c.bytes
						*n++
						*bytes += c.bytes
					}
				}
				return nil
			}()
			if err != nil {
				return err
			}
		}
		return nil
	}

	// First the old ones, then the oldest of the rest until they fit.
	if err := pass(old, func() bool { return true }, &total.Old, &total.OldBytes); err != nil {
		return total, err
	}
	over := func() bool { return maxBytes > 0 && used > maxBytes }
	if err := pass(clips, over, &total.Over, &total.OverBytes); err != nil {
		return total, err
	}

	// Still over: say so when the protected clips are the reason.
	if over() {
		var kept int64
		for _, c := range clips {
			if c.keep || p.set[clipRef(c)] {
				kept += c.bytes
			}
		}
		total.KeptOver = kept > maxBytes
	}
	return total, r.err()
}

// clearUnnamedClips deletes the clips of the visits ClearUnnamed clears.
func (s *Store) clearUnnamedClips(ctx context.Context, before time.Time) (n int, bytes int64, err error) {
	r, err := s.clipRemover()
	if err != nil {
		return 0, 0, err
	}
	defer r.close()
	const which = `v.end_ms<? AND ` + unnamedToGo
	clips, err := s.clipsWhere(which, ms(before), ms(before))
	if err != nil {
		return 0, 0, err
	}
	for chunk := range slices.Chunk(clips, clipBatch) {
		if err := ctx.Err(); err != nil {
			return n, bytes, err
		}
		err := func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, c := range chunk {
				// Asked again now that nothing can change: the owner may
				// have marked or kept the visit since the list was made.
				still, err := s.clipsWhere(which+` AND v.run=? AND v.id=?`, ms(before), ms(before), c.run, c.id)
				if err != nil {
					return err
				}
				for _, c := range still {
					ok, err := r.remove(c)
					if err != nil {
						return err
					}
					if ok {
						n++
						bytes += c.bytes
					}
				}
			}
			return nil
		}()
		if err != nil {
			return n, bytes, err
		}
	}
	return n, bytes, r.err()
}
