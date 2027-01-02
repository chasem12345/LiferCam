package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Bulk actions (bulk.go) are recorded and undone here too. Unlike the Check
// page's answers they may replace or remove a mark, so each visit also records
// what it had before.

// An answer on the Check page changes many visits and the feeder's answers at
// once. ApplyChange makes it and keeps a record of exactly what it changed, so
// that UndoChange can put back those visits and answers and nothing else.
//
// The bulk answers only ever mark visits that had no mark, or only an unclear
// one, so undoing means deleting the marks the answer wrote, or putting the
// unclear one back. A mark or feeder answer the owner has
// changed since is not what the answer left, and is left alone.

// ErrNoChange is returned when there is no such change to undo: it was undone
// already, or it is too old (only the newest changesKept are kept).
var ErrNoChange = errors.New("store: there is no such change")

const changesKept = 20

// The kinds of change.
const (
	OpNamed   = "named"   // visits the program named From, marked To ("" = not known)
	OpWaiting = "waiting" // visits waiting under the first guess From, marked To (To == From: confirmed)
	OpYes     = "yes"     // the feeder answer yes for From
	OpNever   = "never"   // the feeder answer never for From, from a heard bird
	// OpHeardNo takes out every detection of From that is waiting on the Check
	// page ("not this bird"), as the "Not this bird" button of one sound does;
	// with Never it also answers never.
	OpHeardNo = "heardno"
)

// Op says what to do.
type Op struct {
	Kind  string `json:"kind"`
	From  string `json:"from"`
	To    string `json:"to"`
	Never bool   `json:"never"` // also answer "never" for From
}

// Change is a change that was made and can still be undone.
type Change struct {
	ID     int64
	At     time.Time
	Op     Op
	Visits int // how many visits it changed
	// Skipped is how many visits a bulk "right" left as they were.
	Skipped int
	Heard   int // how many heard detections it took out
}

// heardUndo is one run of sound a change took out, and the time it wrote.
type heardUndo struct {
	ID   int64 `json:"id"`
	AtMS int64 `json:"at"`
}

type markUndo struct {
	Run     string `json:"run"`
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	Species string `json:"species"`
	AtMS    int64  `json:"at"`
	// Before is the mark the visit had, nil for none. Gone says the change took
	// the mark away, so Verdict and the rest are empty.
	Before *markState `json:"before,omitempty"`
	Gone   bool       `json:"gone,omitempty"`
}

// feederUndo is one species' answer before and after the change.
type feederUndo struct {
	Species   string `json:"species"`
	HadBefore bool   `json:"hadBefore"`
	Before    string `json:"before"`
	BeforeMS  int64  `json:"beforeAt"`
	HasAfter  bool   `json:"hasAfter"`
	After     string `json:"after"`
	AfterMS   int64  `json:"afterAt"`
}

type changeDetail struct {
	Op      Op           `json:"op"`
	Marks   []markUndo   `json:"marks"`
	Feeders []feederUndo `json:"feeders"`
	Kept    []keptUndo   `json:"kept,omitempty"`
	Heard   []heardUndo  `json:"heard,omitempty"`
	Skipped int          `json:"skipped,omitempty"`
}

// takeOutHeard marks every detection of a species in the live runs "not this
// bird" at the time at, and lists them.
func takeOutHeard(q querier, species string, at int64) ([]heardUndo, error) {
	rows, err := q.Query(`SELECT v.rowid FROM heard v WHERE v.species=? AND v.not_bird_ms=0 AND v.held=0 AND v.run IN `+liveRuns, species)
	if err != nil {
		return nil, err
	}
	var out []heardUndo
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, heardUndo{id, at})
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, h := range out {
		if _, err := q.Exec(`UPDATE heard SET not_bird_ms=? WHERE rowid=?`, at, h.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// appendFeeder records one species' answer before and after, when they differ.
func appendFeeder(to []feederUndo, sp string, before, after map[string]FeederRow) []feederUndo {
	b, had := before[sp]
	a, has := after[sp]
	if had == has && b == a {
		return to
	}
	return append(to, feederUndo{Species: sp, HadBefore: had, Before: b.Answer, BeforeMS: ms(b.At),
		HasAfter: has, After: a.Answer, AfterMS: ms(a.At)})
}

// keepChange files a change for undoing, forgetting the oldest.
func keepChange(q querier, at int64, raw []byte) (int64, error) {
	res, err := q.Exec(`INSERT INTO changes (at_ms, detail) VALUES (?,?)`, at, string(raw))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = q.Exec(`DELETE FROM changes WHERE id <= ?`, id-changesKept)
	return id, err
}

// ApplyChange makes op and records it for UndoChange.
func (s *Store) ApplyChange(op Op) (Change, error) {
	if !validSpecies(op.From) || (op.To != "" && !validSpecies(op.To)) {
		return Change{}, ErrBadInput
	}
	switch op.Kind {
	case OpNamed, OpWaiting:
	case OpYes:
		op.To = ""
	case OpNever:
		op.To, op.Never = "", true
	case OpHeardNo:
		op.To = ""
	default:
		return Change{}, ErrBadInput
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
	unclear, err := unclearMarks(tx)
	if err != nil {
		return Change{}, err
	}
	var refs []VisitRef
	var heard []heardUndo
	at := now()
	switch op.Kind {
	case OpNamed:
		refs, err = renameNamed(tx, op.From, op.To)
	case OpWaiting:
		refs, err = renameWaiting(tx, op.From, op.To)
	case OpYes:
		err = setFeeder(tx, op.From, AnswerYes)
	case OpHeardNo:
		heard, err = takeOutHeard(tx, op.From, ms(at))
	}
	if err == nil && op.Never {
		err = setFeeder(tx, op.From, AnswerNever)
	}
	if err != nil {
		return Change{}, err
	}
	after, err := feederOf(tx)
	if err != nil {
		return Change{}, err
	}
	d := changeDetail{Op: op, Heard: heard}
	for _, r := range refs {
		var m markUndo
		m.Run, m.ID = r.Run, r.ID
		if err := tx.QueryRow(`SELECT verdict, species, at_ms FROM marks WHERE run=? AND visit_id=?`, r.Run, r.ID).Scan(&m.Verdict, &m.Species, &m.AtMS); err != nil {
			return Change{}, err
		}
		m.Before = unclear[r]
		d.Marks = append(d.Marks, m)
	}
	species := []string{op.From}
	if op.To != "" && op.To != op.From {
		species = append(species, op.To)
	}
	for _, sp := range species {
		d.Feeders = appendFeeder(d.Feeders, sp, before, after)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return Change{}, err
	}
	id, err := keepChange(tx, ms(at), raw)
	if err != nil {
		return Change{}, err
	}
	return Change{ID: id, At: at, Op: op, Visits: len(refs), Heard: len(heard)}, tx.Commit()
}

// unclearMarks lists the unclear marks: the only ones an answer on the Check
// page may write over.
func unclearMarks(q querier) (map[VisitRef]*markState, error) {
	rows, err := q.Query(`SELECT run, visit_id, verdict, species, at_ms FROM marks WHERE verdict='unclear'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[VisitRef]*markState{}
	for rows.Next() {
		var r VisitRef
		var m markState
		if err := rows.Scan(&r.Run, &r.ID, &m.Verdict, &m.Species, &m.AtMS); err != nil {
			return nil, err
		}
		out[r] = &m
	}
	return out, rows.Err()
}

// ChangeByID returns a change that can still be undone.
func (s *Store) ChangeByID(id int64) (Change, bool, error) {
	var at int64
	var raw string
	err := s.db.QueryRow(`SELECT at_ms, detail FROM changes WHERE id=?`, id).Scan(&at, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, false, nil
	}
	if err != nil {
		return Change{}, false, err
	}
	var d changeDetail
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return Change{}, false, nil // a damaged record cannot be undone
	}
	return Change{ID: id, At: fromMS(at), Op: d.Op, Visits: len(d.Marks) + len(d.Kept), Skipped: d.Skipped, Heard: len(d.Heard)}, true, nil
}

// Undone says what UndoChange did.
type Undone struct {
	Visits int // visits put back as they were
	Heard  int // heard detections put back
	// Left is how many visits and feeder answers were not put back because the
	// owner changed them after the answer.
	Left int
}

// UndoChange puts back the visits and feeder answers that change id altered,
// except those changed since, and forgets the change.
func (s *Store) UndoChange(id int64) (Undone, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return Undone{}, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	var raw string
	err = tx.QueryRow(`SELECT detail FROM changes WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Undone{}, ErrNoChange
	}
	if err != nil {
		return Undone{}, err
	}
	var d changeDetail
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return Undone{}, ErrNoChange
	}
	var u Undone
	for _, m := range d.Marks {
		res, err := undoMark(tx, m)
		if err != nil {
			return Undone{}, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			u.Visits++
		} else {
			u.Left++
		}
	}
	for _, k := range d.Kept {
		var res sql.Result
		if k.Added {
			res, err = tx.Exec(`DELETE FROM kept WHERE run=? AND visit_id=? AND at_ms=?`, k.Run, k.ID, k.AtMS)
		} else {
			res, err = tx.Exec(`INSERT OR IGNORE INTO kept (run, visit_id, at_ms)
				SELECT run, id, ? FROM visits WHERE run=? AND id=?`, k.AtMS, k.Run, k.ID)
		}
		if err != nil {
			return Undone{}, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			u.Visits++
		} else {
			u.Left++
		}
	}
	for _, h := range d.Heard {
		// Only when the owner has not put it back, or taken it out again, since.
		res, err := tx.Exec(`UPDATE heard SET not_bird_ms=0 WHERE rowid=? AND not_bird_ms=?`, h.ID, h.AtMS)
		if err != nil {
			return Undone{}, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			u.Heard++
		} else {
			u.Left++
		}
	}
	left, err := undoFeeders(tx, d.Feeders)
	if err != nil {
		return Undone{}, err
	}
	u.Left += left
	if _, err := tx.Exec(`DELETE FROM changes WHERE id=?`, id); err != nil {
		return Undone{}, err
	}
	return u, tx.Commit()
}

// undoFeeders puts the feeder answers back, except those changed since, and
// says how many it left.
func undoFeeders(q querier, feeders []feederUndo) (left int, err error) {
	cur, err := feederOf(q)
	if err != nil {
		return 0, err
	}
	for _, f := range feeders {
		c, has := cur[f.Species]
		if has != f.HasAfter || (has && (c.Answer != f.After || ms(c.At) != f.AfterMS)) {
			left++
			continue
		}
		if f.HadBefore {
			_, err = q.Exec(`INSERT INTO feeder (species, answer, at_ms) VALUES (?,?,?)
				ON CONFLICT (species) DO UPDATE SET answer=excluded.answer, at_ms=excluded.at_ms`, f.Species, f.Before, f.BeforeMS)
		} else {
			_, err = q.Exec(`DELETE FROM feeder WHERE species=?`, f.Species)
		}
		if err != nil {
			return 0, err
		}
	}
	return left, nil
}

// undoMark gives a visit back the mark it had, unless the mark is no longer
// what the change left.
func undoMark(q querier, m markUndo) (sql.Result, error) {
	switch b := m.Before; {
	case m.Gone && b != nil:
		// Only when the visit is still there and has not been marked since.
		return q.Exec(`INSERT OR IGNORE INTO marks (run, visit_id, verdict, species, at_ms)
			SELECT run, id, ?, ?, ? FROM visits WHERE run=? AND id=?`, b.Verdict, b.Species, b.AtMS, m.Run, m.ID)
	case b != nil:
		return q.Exec(`UPDATE marks SET verdict=?, species=?, at_ms=? WHERE run=? AND visit_id=? AND verdict=? AND species=? AND at_ms=?`,
			b.Verdict, b.Species, b.AtMS, m.Run, m.ID, m.Verdict, m.Species, m.AtMS)
	}
	return q.Exec(`DELETE FROM marks WHERE run=? AND visit_id=? AND verdict=? AND species=? AND at_ms=?`,
		m.Run, m.ID, m.Verdict, m.Species, m.AtMS)
}
