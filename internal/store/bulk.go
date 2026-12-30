package store

// One action on many visits at once, from the day page's Select mode. It is
// all or nothing, and records what each visit had before, so that UndoChange
// gives every one of them back exactly what it had (see changes.go).

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// MaxBulk is the most visits one action may name.
const MaxBulk = 1000

// The bulk actions. Delete is not one of them: it cannot be undone (delete.go).
const (
	BulkRight   = "right"
	BulkNotBird = "notbird"
	BulkRenamed = "renamed"
	BulkClear   = "clear"
	BulkKeep    = "keep"
	BulkUnkeep  = "unkeep"
)

// OpBulk is the kind of change a bulk action makes. Its From is the action and
// its To the species of BulkRenamed.
const OpBulk = "bulk"

// ErrTooMany is returned for more than MaxBulk visits, or none.
var ErrTooMany = errors.New("store: between 1 and 1000 visits can be changed at once")

// markState is a mark as it stood.
type markState struct {
	Verdict string `json:"verdict"`
	Species string `json:"species"`
	AtMS    int64  `json:"at"`
}

// keptUndo is one visit that an action started or stopped keeping.
type keptUndo struct {
	Run   string `json:"run"`
	ID    string `json:"id"`
	Added bool   `json:"added"` // else it was taken off
	AtMS  int64  `json:"at"`    // when it was, or had been, kept
}

// unique drops repeated visits and checks the count.
func unique(refs []VisitRef) ([]VisitRef, error) {
	seen := make(map[VisitRef]bool, len(refs))
	out := make([]VisitRef, 0, len(refs))
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	if len(out) == 0 || len(out) > MaxBulk {
		return nil, ErrTooMany
	}
	return out, nil
}

func markNow(q querier, r VisitRef) (*markState, error) {
	var m markState
	err := q.QueryRow(`SELECT verdict, species, at_ms FROM marks WHERE run=? AND visit_id=?`, r.Run, r.ID).Scan(&m.Verdict, &m.Species, &m.AtMS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// ApplyBulk does action to every visit of refs, or to none when one of them is
// gone. species is for BulkRenamed, "" for "I don't know what it is". A visit
// the action would not change (already kept, no mark to clear) is left as it
// is. BulkRight also leaves a visit that has no name from the program to agree
// with: an unnamed one, one the owner gave another name, and one whose species
// is ruled out at the feeder, which saying "right" to many at once must not
// bring back. Those are counted in Skipped.
//
// The returned Change can be undone when its ID is not 0; it is 0 when nothing
// needed changing.
func (s *Store) ApplyBulk(action, species string, refs []VisitRef) (Change, error) {
	switch action {
	case BulkRenamed:
		if species != "" && !validSpecies(species) {
			return Change{}, ErrBadInput
		}
	case BulkRight, BulkNotBird, BulkClear, BulkKeep, BulkUnkeep:
		species = ""
	default:
		return Change{}, ErrBadInput
	}
	refs, err := unique(refs)
	if err != nil {
		return Change{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return Change{}, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	before, err := feederOf(tx)
	if err != nil {
		return Change{}, err
	}
	find, err := tx.Prepare(`SELECT ` + effCols + ` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run=? AND v.id=?`)
	if err != nil {
		return Change{}, err
	}
	defer find.Close()

	d := changeDetail{Op: Op{Kind: OpBulk, From: action, To: species}}
	touched := map[string]bool{} // species whose feeder answer may change
	at := ms(now())
	for _, r := range refs {
		e, err := scanEff(find.QueryRow(r.Run, r.ID), before)
		if errors.Is(err, sql.ErrNoRows) {
			return Change{}, ErrNoVisit
		}
		if err != nil {
			return Change{}, err
		}
		switch action {
		case BulkKeep, BulkUnkeep:
			var keptAt int64
			err := tx.QueryRow(`SELECT at_ms FROM kept WHERE run=? AND visit_id=?`, r.Run, r.ID).Scan(&keptAt)
			has := err == nil
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return Change{}, err
			}
			switch {
			case action == BulkKeep && !has:
				if _, err := tx.Exec(`INSERT INTO kept (run, visit_id, at_ms) VALUES (?,?,?)`, r.Run, r.ID, at); err != nil {
					return Change{}, err
				}
				d.Kept = append(d.Kept, keptUndo{Run: r.Run, ID: r.ID, Added: true, AtMS: at})
			case action == BulkUnkeep && has:
				if _, err := tx.Exec(`DELETE FROM kept WHERE run=? AND visit_id=?`, r.Run, r.ID); err != nil {
					return Change{}, err
				}
				d.Kept = append(d.Kept, keptUndo{Run: r.Run, ID: r.ID, AtMS: keptAt})
			}
		default:
			was, err := markNow(tx, r)
			if err != nil {
				return Change{}, err
			}
			u := markUndo{Run: r.Run, ID: r.ID, Before: was}
			if action == BulkClear {
				if was == nil {
					continue
				}
				if _, err := tx.Exec(`DELETE FROM marks WHERE run=? AND visit_id=?`, r.Run, r.ID); err != nil {
					return Change{}, err
				}
				u.Gone = true
				d.Marks = append(d.Marks, u)
				continue
			}
			stored := e.VisitRow.Species
			if action == BulkRight && (stored == "" || (!e.NotBird && e.Species != stored)) {
				d.Skipped++
				continue
			}
			if err := putMark(tx, r, stored, action, species); err != nil {
				return Change{}, err
			}
			set, err := markNow(tx, r)
			if err != nil {
				return Change{}, err
			}
			u.Verdict, u.Species, u.AtMS = set.Verdict, set.Species, set.AtMS
			d.Marks = append(d.Marks, u)
			switch {
			case action == BulkRight:
				touched[stored] = true
			case species != "":
				touched[species] = true
			}
		}
	}

	changed := len(d.Marks) + len(d.Kept)
	c := Change{At: fromMS(at), Op: d.Op, Visits: changed, Skipped: d.Skipped}
	if changed == 0 {
		return c, nil
	}
	after, err := feederOf(tx)
	if err != nil {
		return Change{}, err
	}
	for sp := range touched {
		d.Feeders = appendFeeder(d.Feeders, sp, before, after)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return Change{}, err
	}
	if c.ID, err = keepChange(tx, at, raw); err != nil {
		return Change{}, err
	}
	return c, tx.Commit()
}
