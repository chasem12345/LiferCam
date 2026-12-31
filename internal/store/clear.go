package store

// Clearing old pictures. Pictures are by far the largest thing kept: the ones
// that are not a visit's best picture go after a number of days the owner
// chooses, and by a second choice every picture of a bird that was not named.
// Only picture and clip files and the pictures' rows in shots are deleted.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Cleared is what ClearOldPictures removed.
type Cleared struct {
	Pictures int
	Bytes    int64
}

// clearBatch is how many pictures are looked at while the writers wait.
const clearBatch = 500

// unanswered is true of a visit v behind a "Not named" card of the Check page:
// from a live run, not marked, and not named because a first guess was never
// recorded in the state. Those are the few sightings where every picture helps
// the owner decide. A "never" answer for that first guess hides the card, but
// taking it back on the Feeder list shows it again, so such a visit counts as
// unanswered too.
//
// A visit behind a "New to this feeder" card is not kept back: the card shows
// visits' best pictures, which always stay, and every species starts as new, so
// keeping those would mean nothing is ever cleared until each one is answered.
const unanswered = `(v.run IN ` + liveRuns + `
	AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.run=v.run AND m.visit_id=v.id AND m.verdict<>'unclear')
	AND v.species='' AND EXISTS (SELECT 1 FROM tracks w WHERE w.run=v.run AND w.camera=v.camera
	        AND w.visit_id=v.id AND w.species='' AND w.note LIKE 'never recorded%'))`

// keptForGood is true of a visit v the owner keeps for good.
const keptForGood = `EXISTS (SELECT 1 FROM kept k WHERE k.run=v.run AND k.visit_id=v.id)`

// ClearOldPictures deletes the pictures of live runs taken before the time
// given, except those that are a visit's best picture, those of a visit that is
// still open, those of a visit that waits for the owner's answer, those of a
// visit kept for good and those of the first and newest counted visit of each
// species. A replay's pictures are never cleared: their times are the
// recording's, so they would count as old at once. A visit left open by a run
// that was cut off (its last sighting is older than the time given) no longer
// counts as open. It works in batches, so that saving is never held up for
// long, and stops early when ctx ends.
//
// A file that is already gone counts as cleared. A file that cannot be deleted,
// or whose path leads out of the picture folder, is left alone with its row;
// the others are still cleared and the error says how many were left.
func (s *Store) ClearOldPictures(ctx context.Context, before time.Time) (Cleared, error) {
	var p protected
	return s.clearPictures(ctx, func(after, upTo int64) ([]oldShot, error) {
		olds, err := s.oldShots(`SELECT s.rowid, s.file, s.run,
			COALESCE((SELECT t.visit_id FROM tracks t WHERE t.run=s.run AND t.camera=s.camera AND t.id=s.track_id),'')
			FROM shots s WHERE s.rowid>? AND s.rowid<=? AND s.time_ms<?
			AND s.run IN `+liveRuns+`
			AND NOT EXISTS (SELECT 1 FROM visits v WHERE v.best_file=s.file)
			AND NOT EXISTS (SELECT 1 FROM tracks t JOIN visits v ON v.run=t.run AND v.camera=t.camera AND v.id=t.visit_id
				WHERE t.run=s.run AND t.camera=s.camera AND t.id=s.track_id
				AND ((v.closed=0 AND v.end_ms>=?) OR `+keptForGood+` OR `+unanswered+`))
			ORDER BY s.rowid`, after, upTo, ms(before), ms(before))
		if err != nil {
			return nil, err
		}
		return filter(s, &p, olds, func(o oldShot) VisitRef { return o.visit })
	}, false)
}

// unnamedToGo is true of a visit v that the rule for birds that were not named
// clears: no name, no mark, not kept for good, not waiting on the Check page
// and not still open. Its one argument is the time the pictures must be older
// than. Such a visit never counts, so it is never a species' first or newest.
const unnamedToGo = `(v.species=''
	AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.run=v.run AND m.visit_id=v.id)
	AND NOT ` + keptForGood + `
	AND NOT ` + unanswered + `
	AND NOT (v.closed=0 AND v.end_ms>=?))`

// ClearedUnnamed is what ClearUnnamed removed.
type ClearedUnnamed struct {
	Pictures, Clips  int
	Bytes, ClipBytes int64
}

// ClearUnnamed deletes, for live runs, every picture taken before the time
// given of a visit that has no name and no mark from the owner, its best
// picture included, and of a sighting that did not become a visit. Such a
// visit's clip goes too, when the visit ended before that time. A visit kept
// for good, still open or waiting on the Check page is left alone. Paths and
// failures are treated as by ClearOldPictures.
func (s *Store) ClearUnnamed(ctx context.Context, before time.Time) (ClearedUnnamed, error) {
	pics, err := s.clearPictures(ctx, func(after, upTo int64) ([]oldShot, error) {
		return s.oldShots(`SELECT s.rowid, s.file, s.run, '' FROM shots s
			WHERE s.rowid>? AND s.rowid<=? AND s.time_ms<?
			AND s.run IN `+liveRuns+`
			AND NOT EXISTS (SELECT 1 FROM visits v WHERE v.best_file=s.file AND NOT `+unnamedToGo+`)
			AND NOT EXISTS (SELECT 1 FROM tracks t JOIN visits v ON v.run=t.run AND v.camera=t.camera AND v.id=t.visit_id
				WHERE t.run=s.run AND t.camera=s.camera AND t.id=s.track_id AND NOT `+unnamedToGo+`)
			ORDER BY s.rowid`, after, upTo, ms(before), ms(before), ms(before))
	}, true)
	out := ClearedUnnamed{Pictures: pics.Pictures, Bytes: pics.Bytes}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	clips, bytes, clipErr := s.clearUnnamedClips(ctx, before)
	out.Clips, out.ClipBytes = clips, bytes
	return out, errors.Join(err, clipErr)
}

type oldShot struct {
	row   int64
	file  string
	visit VisitRef // "" as id when it is in none
}

func (s *Store) oldShots(query string, args ...any) ([]oldShot, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	var olds []oldShot
	for rows.Next() {
		var o oldShot
		if err := rows.Scan(&o.row, &o.file, &o.visit.Run, &o.visit.ID); err != nil {
			rows.Close()
			return nil, err
		}
		olds = append(olds, o)
	}
	return olds, errors.Join(rows.Err(), rows.Close())
}

// choose picks, among the rows of shots after one and up to another, those to
// delete. It is called with the writers' lock held.
type choose func(after, upTo int64) ([]oldShot, error)

// clearPictures goes through shots in batches and deletes what pick chooses.
// forget also takes a deleted picture off the visit it was the best one of, so
// that no page asks for it.
func (s *Store) clearPictures(ctx context.Context, pick choose, forget bool) (Cleared, error) {
	var total Cleared
	// Root refuses every path, symbolic links included, that leaves the folder.
	root, err := os.OpenRoot(s.MediaDir())
	if err != nil {
		return total, fmt.Errorf("the picture folder cannot be opened: %w", err)
	}
	defer root.Close()

	var last int64
	var left int
	var why error
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		b, err := s.clearBatch(ctx, root, pick, forget, last)
		total.Pictures += b.cleared.Pictures
		total.Bytes += b.cleared.Bytes
		s.removeEmptyFolders(root, b.folders)
		if err != nil {
			return total, err
		}
		left += b.left
		if why == nil {
			why = b.why
		}
		if b.upTo == 0 {
			break
		}
		last = b.upTo
	}
	if left > 0 {
		return total, fmt.Errorf("%d old pictures could not be cleared: %w", left, why)
	}
	return total, nil
}

type batch struct {
	upTo    int64 // the last row looked at, 0 when there are no more
	cleared Cleared
	folders []string // folders a file was taken from
	left    int
	why     error
}

// clearBatch looks at the next rows of shots after the one given. It holds the
// writers' lock, so that no answer or visit changes between choosing a picture
// and deleting it.
func (s *Store) clearBatch(ctx context.Context, root *os.Root, pick choose, forget bool, after int64) (batch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b batch
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(rowid),0) FROM (SELECT rowid FROM shots WHERE rowid>? ORDER BY rowid LIMIT ?)`,
		after, clearBatch).Scan(&b.upTo); err != nil || b.upTo == 0 {
		return b, err
	}
	olds, err := pick(after, b.upTo)
	if err != nil || len(olds) == 0 {
		return b, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return b, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	var gone Cleared
	for _, o := range olds {
		if ctx.Err() != nil {
			break // what is already deleted still loses its row
		}
		size, err := removePicture(root, o.file)
		if err != nil {
			b.left++
			b.why = err
			continue
		}
		if _, err := tx.Exec(`DELETE FROM shots WHERE rowid=?`, o.row); err != nil {
			return b, err
		}
		if forget {
			if _, err := tx.Exec(`UPDATE visits SET best_file='' WHERE best_file=?`, o.file); err != nil {
				return b, err
			}
		}
		gone.Pictures++
		gone.Bytes += size
		if dir := path.Dir(o.file); !slices.Contains(b.folders, dir) {
			b.folders = append(b.folders, dir)
		}
	}
	if err := tx.Commit(); err != nil {
		return b, err
	}
	b.cleared = gone
	return b, nil
}

var errOutside = errors.New("a picture's path leads out of the picture folder")

// picturePath says whether a path from the database stays inside the picture
// folder: relative, with forward slashes and no "..".
func picturePath(file string) bool {
	return !strings.HasPrefix(file, "/") && !strings.Contains(file, `\`) &&
		!slices.Contains(strings.Split(file, "/"), "..") &&
		path.Clean(file) != "." && filepath.IsLocal(filepath.FromSlash(file))
}

// removePicture deletes one picture and says how large it was, 0 when it was
// already gone.
func removePicture(root *os.Root, file string) (int64, error) {
	if !picturePath(file) {
		return 0, errOutside
	}
	name := filepath.FromSlash(file)
	st, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if st.IsDir() {
		return 0, errors.New("a picture's path names a folder")
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	return st.Size(), nil
}

// removeEmptyFolders removes each folder that is now empty, and then its
// parents, but never the picture folder itself.
func (s *Store) removeEmptyFolders(root *os.Root, folders []string) {
	// SaveTrack makes a folder and then writes into it: not in between.
	s.folders.Lock()
	defer s.folders.Unlock()
	removeEmptyFolders(root, folders)
}

// removeEmptyFolders is the same for any folder clips are kept in; the caller
// holds the lock of those who write there.
func removeEmptyFolders(root *os.Root, folders []string) {
	for _, dir := range folders {
		for ; dir != "." && picturePath(dir); dir = path.Dir(dir) {
			name := filepath.FromSlash(dir)
			if st, err := root.Lstat(name); err != nil || !st.IsDir() {
				break
			}
			if root.Remove(name) != nil {
				break // not empty
			}
		}
	}
}
