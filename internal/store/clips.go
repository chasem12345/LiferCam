package store

// Video clips of visits: where each one is, and clearing them. A visit keeps
// its clip's path (with forward slashes), which folder that is in
// (clipfolder.go) and its size. The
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
	{"visits", "clip_where", "TEXT NOT NULL DEFAULT ''"}, // clipfolder.go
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
	// Not in the schema: the column may only just have been added.
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS visits_clip ON visits (clip_file)`)
	return err
}

// SaveClip moves the clip file at src into the clip folder, or into the
// picture folder when none is set or it cannot be used, and records it for the
// visit, returning its path there. ErrNoVisit means there is no such visit
// (src is then left where it is).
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
	if _, err := os.Stat(src); err != nil {
		return "", fmt.Errorf("the clip could not be kept: %w", err)
	}
	var size int64
	where := s.ClipFolder()
	if where != "" {
		if size, err = s.putClip(where, rel, src); err != nil {
			s.folderDown(where, err)
			where = ""
		} else {
			s.folderUp(where)
		}
	}
	if where == "" {
		if size, err = s.takeFile(src, filepath.Join(s.MediaDir(), filepath.FromSlash(rel))); err != nil {
			return "", fmt.Errorf("the clip could not be kept: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE visits SET clip_file=?, clip_where=?, clip_bytes=? WHERE run=? AND id=?`, rel, where, size, run, visitID)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = ErrNoVisit
		}
	}
	if err != nil {
		os.Remove(filepath.Join(s.clipDir(where), filepath.FromSlash(rel)))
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
	return copyFile(src, dst)
}

// copyFile copies src to dst, which is never there half written, and returns
// its size.
func copyFile(src, dst string) (int64, error) {
	st, err := os.Stat(src)
	if err != nil {
		return 0, err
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
	// A network share may only say at the end that the bytes did not arrive.
	if err == nil {
		err = out.Sync()
	}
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
	where             string // the folder file is in, "" for the picture folder
	heard             int64  // the row of a heard bird's recording, 0 for a video
	keep              bool   // a recording that is its species' first or newest: never removed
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
	rows, err := s.db.Query(`SELECT v.run, v.id, v.clip_file, v.clip_where, v.clip_bytes, v.start_ms, v.end_ms FROM visits v
		WHERE v.clip_file<>'' AND v.run IN `+liveRuns+` AND `+where+` ORDER BY v.start_ms, v.run, v.id`, args...)
	if err != nil {
		return nil, err
	}
	var clips []clip
	for rows.Next() {
		var c clip
		if err := rows.Scan(&c.run, &c.id, &c.file, &c.where, &c.bytes, &c.start, &c.end); err != nil {
			rows.Close()
			return nil, err
		}
		clips = append(clips, c)
	}
	return clips, errors.Join(rows.Err(), rows.Close())
}

// clipRemover deletes clips and remembers what could not be deleted and which
// folders to tidy. It works in the picture folder and in any clip folder a
// clip is in.
type clipRemover struct {
	s       *Store
	roots   map[string]*os.Root // by clip_where; nil for a folder that is away
	folders map[string][]string
	left    int
	why     error
}

func (s *Store) clipRemover() (*clipRemover, error) {
	root, err := os.OpenRoot(s.MediaDir())
	if err != nil {
		return nil, fmt.Errorf("the picture folder cannot be opened: %w", err)
	}
	return &clipRemover{s: s, roots: map[string]*os.Root{"": root}, folders: map[string][]string{}}, nil
}

// root is the folder of a clip_where, nil when it cannot be reached.
func (r *clipRemover) root(where string) *os.Root {
	root, seen := r.roots[where]
	if seen {
		return root
	}
	err := r.s.answer(where, clipLookWait, func() error { return ClipFolderThere(where) })
	if err == nil {
		root, err = os.OpenRoot(where)
	}
	if err != nil {
		r.s.folderDown(where, err)
		root = nil
	}
	r.roots[where] = root
	return root
}

// reachable leaves out the clips whose folder is away: they can be neither
// cleared nor, for now, counted against the room.
func (r *clipRemover) reachable(clips []clip) []clip {
	return slices.DeleteFunc(clips, func(c clip) bool { return r.root(c.where) == nil })
}

func (r *clipRemover) close() {
	for where, root := range r.roots {
		if root == nil {
			continue
		}
		if where == "" {
			r.s.removeEmptyFolders(root, r.folders[where])
		} else if r.s.clipFolders.TryLock() {
			// Not waited for: a clip stuck on its way to a dead share holds it,
			// and an empty folder does no harm.
			removeEmptyFolders(root, r.folders[where])
			r.s.clipFolders.Unlock()
		}
		root.Close()
	}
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
	root := r.root(c.where)
	// Asked again: a folder that has gone since would read as "already
	// deleted", and the clip would be forgotten while it is still on the drive.
	if root != nil && c.where != "" {
		if _, err := root.Lstat(ClipMark); err != nil {
			root = nil
		}
	}
	if root == nil {
		r.left, r.why = r.left+1, ErrClipFolder
		return false, nil
	}
	for _, f := range files {
		if _, err := removePicture(root, f); err != nil {
			r.left, r.why = r.left+1, err
			return false, nil
		}
	}
	var err error
	if c.heard != 0 {
		_, err = r.s.db.Exec(`UPDATE heard SET sound_file='', sound_bytes=0 WHERE rowid=?`, c.heard)
	} else {
		_, err = r.s.db.Exec(`UPDATE visits SET clip_file='', clip_where='', clip_bytes=0 WHERE run=? AND id=?`, c.run, c.id)
	}
	if err != nil {
		return false, err
	}
	if dir := path.Dir(c.file); !slices.Contains(r.folders[c.where], dir) {
		r.folders[c.where] = append(r.folders[c.where], dir)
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
// picture folder or a clip folder; a clip that cannot be deleted is left as it
// is and the error says how many were. The clips of a clip folder that is away
// wait until it is back: they are not counted, so that no other clip goes in
// their place.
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
	clips = r.reachable(append(clips, sounds...))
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
	for chunk := range slices.Chunk(r.reachable(clips), clipBatch) {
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
