package store

// Deleting visits, for good: the visit, its sightings, their pictures, its
// clip, its mark and its "keep" all go. Nothing is left behind that says the
// visit happened, so no list or count needs to know about deleted ones, and its
// sightings do not turn into "sightings that did not become visits".
//
// No marker is kept of a deleted visit. The only thing that writes a visit is
// the run that is making it, and only while the visit is open (a closed visit
// never changes, package visit); such a visit is refused here. A replay of the
// same footage is a new run with visits of its own.
//
// The feeder's species answers stay: they are the owner's, about the species.

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
)

// NoDeleteError says why visits cannot be deleted.
type NoDeleteError struct {
	Kept int // how many of them are kept for good
	Open int // how many are still going on
}

func (e NoDeleteError) Error() string {
	return fmt.Sprintf("store: %d visits are kept for good and %d are still going on", e.Kept, e.Open)
}

// Deleted is what DeleteVisits removed.
type Deleted struct{ Visits, Files int }

type doomed struct {
	ref    VisitRef
	camera string
	files  []string
	// The clip, when it is in a clip folder (clipfolder.go).
	away, where string
}

// deletable reads the visits and says why they cannot all be deleted: one is
// gone (ErrNoVisit), kept for good, or open in the run being made now
// (activeRun, "" when this program makes none).
func (s *Store) deletable(refs []VisitRef, activeRun string) ([]doomed, error) {
	out := make([]doomed, 0, len(refs))
	var no NoDeleteError
	for _, r := range refs {
		d := doomed{ref: r}
		var best, clip, where string
		var closed, kept bool
		err := s.db.QueryRow(`SELECT v.camera, v.closed, v.best_file, v.clip_file, v.clip_where, `+keptForGood+` FROM visits v WHERE v.run=? AND v.id=?`,
			r.Run, r.ID).Scan(&d.camera, &closed, &best, &clip, &where, &kept)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoVisit
		}
		if err != nil {
			return nil, err
		}
		if kept {
			no.Kept++
		}
		if !closed && activeRun != "" && r.Run == activeRun {
			no.Open++
		}
		if where != "" && clip != "" {
			d.away, d.where, clip = clip, where, ""
		}
		for _, f := range []string{best, clip} {
			if f != "" {
				d.files = append(d.files, f)
			}
		}
		out = append(out, d)
	}
	if no.Kept > 0 || no.Open > 0 {
		return nil, no
	}
	return out, nil
}

// CanDelete says whether DeleteVisits would refuse these visits, and why.
func (s *Store) CanDelete(refs []VisitRef, activeRun string) (int, error) {
	refs, err := unique(refs)
	if err != nil {
		return 0, err
	}
	_, err = s.deletable(refs, activeRun)
	return len(refs), err
}

// DeleteVisits deletes every visit of refs, or none when one of them may not
// go. The files are removed before the rows: if one cannot be removed, every
// row stays and deleting again finishes the job, so no picture is ever left on
// the disk with nothing that knows about it. A path that leads out of the
// picture folder stops the whole action before anything is removed, and so
// does a clip folder that is away (ErrClipFolder).
func (s *Store) DeleteVisits(refs []VisitRef, activeRun string) (Deleted, error) {
	refs, err := unique(refs)
	if err != nil {
		return Deleted{}, err
	}
	// Root refuses every path, symbolic links included, that leaves the folder.
	root, err := os.OpenRoot(s.MediaDir())
	if err != nil {
		return Deleted{}, fmt.Errorf("the picture folder cannot be opened: %w", err)
	}
	defer root.Close()
	away := &clipRemover{s: s, roots: map[string]*os.Root{}, folders: map[string][]string{}}
	defer away.close()
	out, folders, err := s.deleteLocked(root, away, refs, activeRun)
	s.removeEmptyFolders(root, folders)
	return out, err
}

func (s *Store) deleteLocked(root *os.Root, away *clipRemover, refs []VisitRef, activeRun string) (out Deleted, folders []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gone, err := s.deletable(refs, activeRun)
	if err != nil {
		return out, nil, err
	}
	pictures, err := s.db.Prepare(`SELECT s.file FROM tracks t JOIN shots s ON s.run=t.run AND s.camera=t.camera AND s.track_id=t.id
		WHERE t.run=? AND t.visit_id=?`)
	if err != nil {
		return out, nil, err
	}
	defer pictures.Close()
	for i := range gone {
		d := &gone[i]
		rows, err := pictures.Query(d.ref.Run, d.ref.ID)
		if err != nil {
			return out, nil, err
		}
		for rows.Next() {
			var f string
			if err := rows.Scan(&f); err != nil {
				rows.Close()
				return out, nil, err
			}
			d.files = append(d.files, f)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return out, nil, err
		}
		slices.Sort(d.files) // the best picture is one of the pictures
		d.files = slices.Compact(d.files)
		for _, f := range d.files {
			if !picturePath(f) {
				return out, nil, errOutside
			}
		}
		if d.away != "" {
			if !picturePath(d.away) {
				return out, nil, errOutside
			}
			if away.root(d.where) == nil {
				return out, nil, ErrClipFolder
			}
		}
	}
	for _, d := range gone {
		if d.away != "" {
			if _, err := removePicture(away.root(d.where), d.away); err != nil {
				return out, folders, fmt.Errorf("a clip could not be deleted, so the visits stay: %w", err)
			}
			out.Files++
			if dir := path.Dir(d.away); !slices.Contains(away.folders[d.where], dir) {
				away.folders[d.where] = append(away.folders[d.where], dir)
			}
		}
		for _, f := range d.files {
			if _, err := removePicture(root, f); err != nil {
				return out, folders, fmt.Errorf("a picture could not be deleted, so the visits stay: %w", err)
			}
			out.Files++
			if dir := path.Dir(f); !slices.Contains(folders, dir) {
				folders = append(folders, dir)
			}
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return out, folders, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, d := range gone {
		for _, q := range []string{
			`DELETE FROM shots WHERE run=?1 AND camera=?3 AND track_id IN (SELECT id FROM tracks WHERE run=?1 AND visit_id=?2 AND camera=?3)`,
			`DELETE FROM tracks WHERE run=?1 AND visit_id=?2 AND camera=?3`,
			`DELETE FROM marks WHERE run=?1 AND visit_id=?2 AND ?3<>''`,
			`DELETE FROM kept WHERE run=?1 AND visit_id=?2 AND ?3<>''`,
			`DELETE FROM labels WHERE run=?1 AND visit_id=?2 AND ?3<>''`,
			`DELETE FROM visits WHERE run=?1 AND id=?2 AND camera=?3`,
		} {
			if _, err := tx.Exec(q, d.ref.Run, d.ref.ID, d.camera); err != nil {
				return out, folders, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return out, folders, err
	}
	out.Visits = len(gone)
	return out, folders, nil
}
