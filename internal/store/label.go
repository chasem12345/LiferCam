package store

// The Label page: the owner says what a sample of visits really were, as an
// answer key for judging bird finders and namers on this feeder. An answer is
// an ordinary mark (review.go), so the rest of the program reacts to it as to
// any other. The labels table remembers which visits were drawn here.
//
// The sample is drawn from the closed visits of live runs that have a picture
// and no mark, half from those whose name was unsure and half from the rest.
// Within a half the order is a fixed shuffle worked out from each visit's row,
// so loading the page again does not reshuffle it.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
)

// UnsureBelow is how sure a name must be for its visit not to be drawn as one
// whose name was unsure. A visit with no name is unsure too.
const UnsureBelow = 0.9

// ErrLabelled is returned for an answer to a visit that has one already.
var ErrLabelled = errors.New("store: that visit is answered already")

// toLabel is true of a visit v that may still be drawn.
const toLabel = `v.run IN ` + liveRuns + ` AND v.closed=1 AND v.best_file<>''
	AND NOT EXISTS (SELECT 1 FROM marks m WHERE m.run=v.run AND m.visit_id=v.id)
	AND NOT EXISTS (SELECT 1 FROM labels l WHERE l.run=v.run AND l.visit_id=v.id)`

// NextToLabel returns the visit to show on the Label page: prefer, when it may
// still be drawn, else the next of the half that has fewer answers. ok is false
// when none is left.
func (s *Store) NextToLabel(prefer VisitRef) (ref VisitRef, ok bool, err error) {
	one := func(query string, args ...any) (bool, error) {
		err := s.db.QueryRow(query, args...).Scan(&ref.Run, &ref.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}
	if prefer.Run != "" {
		ok, err = one(`SELECT v.run, v.id FROM visits v WHERE v.run=? AND v.id=? AND `+toLabel, prefer.Run, prefer.ID)
		if ok || err != nil {
			return ref, ok, err
		}
	}
	var unsure, sure int
	if err = s.db.QueryRow(`SELECT COALESCE(SUM(unsure),0), COALESCE(SUM(1-unsure),0) FROM labels WHERE skipped=0`).Scan(&unsure, &sure); err != nil {
		return ref, false, err
	}
	halves := []bool{true, false}
	if unsure > sure {
		halves = []bool{false, true}
	}
	for _, half := range halves {
		ok, err = one(`SELECT v.run, v.id FROM visits v WHERE `+toLabel+` AND (v.species='' OR v.p<?)=?
			ORDER BY (v.rowid*2654435761) & 4294967295, v.run, v.id LIMIT 1`, UnsureBelow, half)
		if ok || err != nil {
			return ref, ok, err
		}
	}
	return VisitRef{}, false, nil
}

// labelUndo is how to take one answer back.
type labelUndo struct {
	Mark    markUndo     `json:"mark"`
	Feeders []feederUndo `json:"feeders,omitempty"`
}

// LabelVisit records an answer given on the Label page: the same mark, and the
// same feeder answer, that SetMark would write. A visit that has a mark already
// is left as it is (ErrLabelled).
func (s *Store) LabelVisit(run, id, verdict, species string) error {
	if !validVerdict(verdict) {
		return ErrBadInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	ref := VisitRef{run, id}
	var stored string
	var p float64
	err = tx.QueryRow(`SELECT species, p FROM visits WHERE run=? AND id=?`, run, id).Scan(&stored, &p)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoVisit
	}
	if err != nil {
		return err
	}
	if verdict == VerdictRight && stored == "" {
		return ErrBadInput // there is no name to agree with
	}
	if was, err := markNow(tx, ref); err != nil {
		return err
	} else if was != nil {
		return ErrLabelled
	}
	before, err := feederOf(tx)
	if err != nil {
		return err
	}
	if err := putMark(tx, ref, stored, verdict, species); err != nil {
		return err
	}
	set, err := markNow(tx, ref)
	if err != nil {
		return err
	}
	after, err := feederOf(tx)
	if err != nil {
		return err
	}
	u := labelUndo{Mark: markUndo{Run: run, ID: id, Verdict: set.Verdict, Species: set.Species, AtMS: set.AtMS}}
	for _, sp := range []string{stored, species} {
		if sp != "" && (len(u.Feeders) == 0 || u.Feeders[0].Species != sp) {
			u.Feeders = appendFeeder(u.Feeders, sp, before, after)
		}
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO labels (run, visit_id, at_ms, skipped, unsure, undo) VALUES (?,?,?,0,?,?)
		ON CONFLICT (run, visit_id) DO UPDATE SET at_ms=excluded.at_ms, skipped=0, unsure=excluded.unsure, undo=excluded.undo`,
		run, id, set.AtMS, stored == "" || p < UnsureBelow, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

// SkipLabel passes over a visit: it is not drawn again until UnskipLabels.
func (s *Store) SkipLabel(run, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO labels (run, visit_id, at_ms, skipped, unsure)
		SELECT run, id, ?, 1, species='' OR p<? FROM visits WHERE run=? AND id=?`, ms(now()), UnsureBelow, run, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var have int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM visits WHERE run=? AND id=?`, run, id).Scan(&have); err != nil {
			return err
		}
		if have == 0 {
			return ErrNoVisit
		}
	}
	return nil
}

// UnskipLabels lets every skipped visit be drawn again.
func (s *Store) UnskipLabels() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM labels WHERE skipped=1`)
	return err
}

// UndoLabel takes back the newest answer or skip of the Label page and returns
// its visit; ok is false when there is none. A mark or feeder answer the owner
// has changed since is left alone.
func (s *Store) UndoLabel() (ref VisitRef, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return ref, false, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	var raw string
	var skipped bool
	err = tx.QueryRow(`SELECT run, visit_id, skipped, undo FROM labels ORDER BY at_ms DESC, rowid DESC LIMIT 1`).
		Scan(&ref.Run, &ref.ID, &skipped, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return VisitRef{}, false, nil
	}
	if err != nil {
		return ref, false, err
	}
	var u labelUndo
	if !skipped && json.Unmarshal([]byte(raw), &u) == nil {
		if _, err := undoMark(tx, u.Mark); err != nil {
			return ref, false, err
		}
		if _, err := undoFeeders(tx, u.Feeders); err != nil {
			return ref, false, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM labels WHERE run=? AND visit_id=?`, ref.Run, ref.ID); err != nil {
		return ref, false, err
	}
	return ref, true, tx.Commit()
}

// LabelTally counts the answers given on the Label page that still stand.
type LabelTally struct {
	Today, Total int
	ByVerdict    map[string]int
	Skipped      int
	CanUndo      bool
}

// LabelCounts counts the Label page's answers; today is those given at since or
// later.
func (s *Store) LabelCounts(since time.Time) (LabelTally, error) {
	t := LabelTally{ByVerdict: map[string]int{}}
	rows, err := s.db.Query(`SELECT l.skipped, COALESCE(m.verdict,''), l.at_ms>=?, COUNT(*) FROM labels l
		LEFT JOIN marks m ON m.run=l.run AND m.visit_id=l.visit_id GROUP BY 1, 2, 3`, ms(since))
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var skipped, today bool
		var verdict string
		var n int
		if err := rows.Scan(&skipped, &verdict, &today, &n); err != nil {
			return t, err
		}
		t.CanUndo = true
		switch {
		case skipped:
			t.Skipped += n
		case verdict != "": // not one whose mark was cleared since
			t.ByVerdict[verdict] += n
			t.Total += n
			if today {
				t.Today += n
			}
		}
	}
	return t, rows.Err()
}

// Where a label came from.
const (
	FromLabelPage = "label"         // given on the Label page
	FromChanged   = "label-changed" // drawn there, and changed on another page since
	FromElsewhere = "other"         // the visit page, Select mode or Check
)

// Label is one mark as the answer key lists it.
type Label struct {
	Run, ID, Camera string
	Start           time.Time
	Name            string // the species the program stored, "" for none
	P               float64
	Verdict         string
	Species         string // of a renamed mark, "" for "I don't know"
	From            string
	Drawn           string // "unsure" or "sure" for a visit drawn on the Label page
	At              time.Time
	Pictures        []string // full paths, the visit's best picture first
}

// Labels lists every mark, oldest visit first. It only reads, and works on a
// database from before the Label page.
func (s *Store) Labels() ([]Label, error) {
	var have int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='labels'`).Scan(&have); err != nil {
		return nil, err
	}
	cols, join := `NULL, 0`, ``
	if have > 0 {
		cols = `l.at_ms, COALESCE(l.unsure,0)`
		join = ` LEFT JOIN labels l ON l.run=m.run AND l.visit_id=m.visit_id AND l.skipped=0`
	}
	rows, err := s.db.Query(`SELECT v.run, v.id, v.camera, v.start_ms, v.species, v.p, v.best_file, m.verdict, m.species, m.at_ms, ` + cols + `
		FROM marks m JOIN visits v ON v.run=m.run AND v.id=m.visit_id` + join + ` ORDER BY v.start_ms, v.run, v.id`)
	if err != nil {
		return nil, err
	}
	var out []Label
	var best []string
	for rows.Next() {
		var l Label
		var start, at int64
		var drawn sql.NullInt64
		var unsure bool
		var file string
		if err := rows.Scan(&l.Run, &l.ID, &l.Camera, &start, &l.Name, &l.P, &file, &l.Verdict, &l.Species, &at, &drawn, &unsure); err != nil {
			rows.Close()
			return nil, err
		}
		l.Start, l.At, l.From = fromMS(start), fromMS(at), FromElsewhere
		if drawn.Valid {
			l.From, l.Drawn = FromChanged, "sure"
			if drawn.Int64 == at {
				l.From = FromLabelPage
			}
			if unsure {
				l.Drawn = "unsure"
			}
		}
		out, best = append(out, l), append(best, file)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	full := func(file string) string { return filepath.Join(s.MediaDir(), filepath.FromSlash(file)) }
	for i := range out {
		l := &out[i]
		if best[i] != "" {
			l.Pictures = append(l.Pictures, full(best[i]))
		}
		prows, err := s.db.Query(`SELECT s.file FROM shots s JOIN tracks t ON t.run=s.run AND t.camera=s.camera AND t.id=s.track_id
			WHERE t.run=? AND t.camera=? AND t.visit_id=? ORDER BY s.quality DESC, s.file`, l.Run, l.Camera, l.ID)
		if err != nil {
			return nil, err
		}
		for prows.Next() {
			var f string
			if err := prows.Scan(&f); err != nil {
				prows.Close()
				return nil, err
			}
			if f != best[i] {
				l.Pictures = append(l.Pictures, full(f))
			}
		}
		if err := errors.Join(prows.Err(), prows.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}
