package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"lifercam/internal/core"
)

// The owner's marks and the feeder's species answers.
//
// A mark belongs to one visit (run + visit id) and says: the name is right
// ("right"), the name is wrong and this is the species ("renamed", with ""
// meaning "I don't know what it is"), it is not a bird ("notbird"), or the
// picture is too poor for a person to tell ("unclear"). An unclear mark records
// that judgement and changes nothing: no name, no count, no feeder answer, and
// the visit waits on the Check page as if it had no mark.
//
// The feeder table holds one answer per species: "yes" (it really comes to
// this feeder) or "never" (do not name it here).
//
// A visit COUNTS for a species only when its effective species is not empty
// and the feeder answer for it is yes or the visit itself carries a right or
// renamed mark. Named visits that are not counted yet are "waiting".

// Verdicts and answers.
const (
	VerdictRight   = "right"
	VerdictRenamed = "renamed"
	VerdictNotBird = "notbird"
	VerdictUnclear = "unclear"

	AnswerYes   = "yes"
	AnswerNever = "never"
)

// ErrNoVisit is returned when a mark names a visit that does not exist.
var ErrNoVisit = errors.New("store: there is no such visit")

// ErrBadInput is returned for a verdict, answer or species id that is not valid.
var ErrBadInput = errors.New("store: that is not a valid verdict, answer or species")

// liveRuns selects the ids of the runs made from live cameras.
const liveRuns = `(SELECT id FROM runs WHERE mode='live')`

// noAnswer is true of a visit whose mark m, if any, says nothing about what it
// was.
const noAnswer = `(m.verdict IS NULL OR m.verdict='unclear')`

var now = time.Now

// querier is what a *sql.DB and a *sql.Tx share.
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// Mark is the owner's mark on a visit.
type Mark struct {
	Verdict string
	Species string // for "renamed": the species chosen, "" for "I don't know"
	At      time.Time
}

// FeederRow is the owner's answer for one species.
type FeederRow struct {
	Species string
	Answer  string
	At      time.Time
}

// VisitRef names a visit; ids are only unique inside a run.
type VisitRef struct{ Run, ID string }

func validSpecies(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == ':':
		default:
			return false
		}
	}
	return true
}

func validVerdict(v string) bool {
	return v == VerdictRight || v == VerdictRenamed || v == VerdictNotBird || v == VerdictUnclear
}

// ---- feeder answers ----

// Feeder returns every feeder answer, by species.
func (s *Store) Feeder() (map[string]FeederRow, error) {
	return feederOf(s.db)
}

func feederOf(q querier) (map[string]FeederRow, error) {
	rows, err := q.Query(`SELECT species, answer, at_ms FROM feeder`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]FeederRow{}
	for rows.Next() {
		var f FeederRow
		var at int64
		if err := rows.Scan(&f.Species, &f.Answer, &at); err != nil {
			return nil, err
		}
		f.At = fromMS(at)
		out[f.Species] = f
	}
	return out, rows.Err()
}

func setFeeder(q querier, species, answer string) error {
	if !validSpecies(species) || (answer != AnswerYes && answer != AnswerNever) {
		return ErrBadInput
	}
	_, err := q.Exec(`INSERT INTO feeder (species, answer, at_ms) VALUES (?,?,?)
		ON CONFLICT (species) DO UPDATE SET answer=excluded.answer, at_ms=excluded.at_ms`, species, answer, ms(now()))
	return err
}

// SetFeeder records the owner's answer for a species, replacing an earlier one.
func (s *Store) SetFeeder(species, answer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return setFeeder(s.db, species, answer)
}

// ClearFeeder takes a species' answer back, so it is waiting for one again.
func (s *Store) ClearFeeder(species string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM feeder WHERE species=?`, species)
	return err
}

// ---- marks ----

// MarkOf returns the mark on a visit; ok is false when it has none.
func (s *Store) MarkOf(run, id string) (m Mark, ok bool, err error) {
	var at int64
	err = s.db.QueryRow(`SELECT verdict, species, at_ms FROM marks WHERE run=? AND visit_id=?`, run, id).Scan(&m.Verdict, &m.Species, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Mark{}, false, nil
	}
	if err != nil {
		return Mark{}, false, err
	}
	m.At = fromMS(at)
	return m, true, nil
}

// putMark writes one mark and the feeder answer it implies. storedSpecies is
// what the program named the visit.
func putMark(q querier, ref VisitRef, storedSpecies, verdict, species string) error {
	switch verdict {
	case VerdictRight:
		species = ""
	case VerdictNotBird, VerdictUnclear:
		species = ""
	case VerdictRenamed:
		if species != "" && !validSpecies(species) {
			return ErrBadInput
		}
	default:
		return ErrBadInput
	}
	if _, err := q.Exec(`INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES (?,?,?,?,?)
		ON CONFLICT (run, visit_id) DO UPDATE SET verdict=excluded.verdict, species=excluded.species, at_ms=excluded.at_ms`,
		ref.Run, ref.ID, verdict, species, ms(now())); err != nil {
		return err
	}
	yes := ""
	switch {
	case verdict == VerdictRight:
		yes = storedSpecies
	case verdict == VerdictRenamed:
		yes = species
	}
	if yes != "" {
		return setFeeder(q, yes, AnswerYes)
	}
	return nil
}

// SetMark marks one visit, replacing an earlier mark. Marking a visit right,
// or renamed to a species, also answers yes for that species at the feeder.
func (s *Store) SetMark(run, id, verdict, species string) error {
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
	var stored string
	err = tx.QueryRow(`SELECT species FROM visits WHERE run=? AND id=?`, run, id).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoVisit
	}
	if err != nil {
		return err
	}
	if err := putMark(tx, VisitRef{run, id}, stored, verdict, species); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearMark takes a visit's mark back.
func (s *Store) ClearMark(run, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM marks WHERE run=? AND visit_id=?`, run, id)
	return err
}

// ---- bulk answers from the Check page ----

// unmarkedOf lists the visits of live runs that the program named species and
// that carry no mark.
func unmarkedOf(q querier, species string) ([]VisitRef, error) {
	rows, err := q.Query(`SELECT v.run, v.id FROM visits v
		LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run IN `+liveRuns+` AND v.species=? AND `+noAnswer+` ORDER BY v.start_ms, v.id`, species)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VisitRef
	for rows.Next() {
		var r VisitRef
		if err := rows.Scan(&r.Run, &r.ID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Waiting is a visit the program left unnamed because its first guess is a
// bird never recorded in the state; it waits for the owner's yes.
type Waiting struct {
	Ref        VisitRef
	Guess      string // the first guess
	P          float64
	Note       string // the note the sighting was saved with
	BestFile   string // the visit's picture
	Candidates []core.Candidate
	Start      time.Time
}

// The + keeps SQLite from going through every unnamed visit by the species
// index; it starts from the sightings, which are far fewer.
func waitingOf(q querier) ([]Waiting, error) {
	rows, err := q.Query(`SELECT t.run, v.id, t.candidates, t.note, t.start_ms, v.best_file
		FROM tracks t JOIN visits v ON v.run=t.run AND v.camera=t.camera AND v.id=t.visit_id
		LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE t.run IN ` + liveRuns + ` AND t.species='' AND t.note LIKE 'never recorded%'
		  AND +v.species='' AND ` + noAnswer + ` ORDER BY t.start_ms, t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Waiting
	seen := map[VisitRef]bool{}
	for rows.Next() {
		var w Waiting
		var cands string
		var st int64
		if err := rows.Scan(&w.Ref.Run, &w.Ref.ID, &cands, &w.Note, &st, &w.BestFile); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(cands), &w.Candidates) //nolint:errcheck // a damaged list shows as none
		if len(w.Candidates) == 0 || w.Candidates[0].ID == "" || seen[w.Ref] {
			continue
		}
		seen[w.Ref] = true // a visit waits under the first guess of its earliest such sighting
		w.Guess, w.P, w.Start = w.Candidates[0].ID, w.Candidates[0].P, fromMS(st)
		out = append(out, w)
	}
	return out, rows.Err()
}

// WaitingSightings lists the visits that wait for a yes because their first
// guess was never recorded in the state, one row per visit, oldest first.
func (s *Store) WaitingSightings() ([]Waiting, error) { return waitingOf(s.db) }

// RenameNamed marks every unmarked visit of live runs that the program named
// from as to ("" = "I don't know what it is"). It returns how many it marked.
// A species given as to is answered yes at the feeder.
func (s *Store) RenameNamed(from, to string) (int, error) {
	if !validSpecies(from) || (to != "" && !validSpecies(to)) {
		return 0, ErrBadInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	refs, err := renameNamed(tx, from, to)
	if err != nil {
		return 0, err
	}
	return len(refs), tx.Commit()
}

func renameNamed(q querier, from, to string) ([]VisitRef, error) {
	refs, err := unmarkedOf(q, from)
	if err != nil {
		return nil, err
	}
	for _, r := range refs {
		if err := putMark(q, r, from, VerdictRenamed, to); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

// RenameWaiting marks every visit waiting under the first guess guess as to
// ("" = "I don't know what it is"); confirming the guess itself is to == guess.
// A species given as to is answered yes at the feeder, even when no visit
// waits for it. It returns how many visits it marked.
func (s *Store) RenameWaiting(guess, to string) (int, error) {
	if !validSpecies(guess) || (to != "" && !validSpecies(to)) {
		return 0, ErrBadInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	refs, err := renameWaiting(tx, guess, to)
	if err != nil {
		return 0, err
	}
	return len(refs), tx.Commit()
}

func renameWaiting(q querier, guess, to string) ([]VisitRef, error) {
	all, err := waitingOf(q)
	if err != nil {
		return nil, err
	}
	var refs []VisitRef
	for _, w := range all {
		if w.Guess != guess {
			continue
		}
		if err := putMark(q, w.Ref, "", VerdictRenamed, to); err != nil {
			return nil, err
		}
		refs = append(refs, w.Ref)
	}
	if to != "" {
		if err := setFeeder(q, to, AnswerYes); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

// ---- reading with the marks applied ----

// EffVisit is a visit with the owner's marks and answers applied.
type EffVisit struct {
	VisitRow
	Mark *Mark // nil when the owner has not marked it
	// Species is what the visit is now: the owner's name, else the program's
	// unless the feeder rules it out. "" is an unknown bird (or not a bird).
	Species string
	// RuledOut is the species the program named when the feeder answer is
	// "never" and the visit shows as an unknown bird for that reason.
	RuledOut string
	NotBird  bool
	Counted  bool // counts in species lists and numbers
	Waiting  bool // named, but its species has no yes yet
}

func effective(v VisitRow, m *Mark, fe map[string]FeederRow) EffVisit {
	e := EffVisit{VisitRow: v, Mark: m, Species: v.Species}
	if m != nil && m.Verdict == VerdictUnclear {
		m = nil // it says nothing about what the visit was
	}
	switch {
	case m != nil && m.Verdict == VerdictNotBird:
		e.NotBird, e.Species = true, ""
		return e
	case m != nil && m.Verdict == VerdictRenamed:
		e.Species = m.Species
	case m == nil && v.Species != "" && fe[v.Species].Answer == AnswerNever:
		e.RuledOut, e.Species = v.Species, ""
	}
	if e.Species != "" {
		if m != nil || fe[e.Species].Answer == AnswerYes {
			e.Counted = true
		} else {
			e.Waiting = true
		}
	}
	return e
}

const effCols = `v.run, v.id, v.camera, v.species, v.p, v.start_ms, v.end_ms, v.count, v.closed, v.best_file, v.tracks_n, v.clip_file, v.clip_bytes, v.area,
	m.verdict, COALESCE(m.species,''), COALESCE(m.at_ms,0)`

func scanEff(sc interface{ Scan(...any) error }, fe map[string]FeederRow) (EffVisit, error) {
	var v VisitRow
	var st, en, at int64
	var closed int
	var verdict sql.NullString
	var msp string
	if err := sc.Scan(&v.Run, &v.ID, &v.Camera, &v.Species, &v.P, &st, &en, &v.Count, &closed, &v.BestFile, &v.Tracks, &v.ClipFile, &v.ClipBytes, &v.Area, &verdict, &msp, &at); err != nil {
		return EffVisit{}, err
	}
	v.Start, v.End, v.Closed = fromMS(st), fromMS(en), closed != 0
	var m *Mark
	if verdict.Valid {
		m = &Mark{Verdict: verdict.String, Species: msp, At: fromMS(at)}
	}
	return effective(v, m, fe), nil
}

// visitScope is the condition on visits v that started in [from, to), of one
// run or, with run "", of every live run. A zero from or to leaves that side
// open. runCol is "v.run", or "+v.run" to keep SQLite from choosing the index
// by run over one by species.
func visitScope(runCol, run string, from, to time.Time) (string, []any) {
	var where string
	var args []any
	if run != "" {
		where = runCol + `=?`
		args = append(args, run)
	} else {
		where = runCol + ` IN ` + liveRuns
	}
	if !from.IsZero() {
		where += ` AND v.start_ms>=?`
		args = append(args, ms(from))
	}
	if !to.IsZero() {
		where += ` AND v.start_ms<?`
		args = append(args, ms(to))
	}
	return where, args
}

// EffVisits lists visits that started in [from, to) with the owner's marks
// applied, newest first. A zero from or to leaves that side open. run "" means
// every live run (a day spans the program's restarts); otherwise just that run.
func (s *Store) EffVisits(run string, from, to time.Time) ([]EffVisit, error) {
	fe, err := s.Feeder()
	if err != nil {
		return nil, err
	}
	where, args := visitScope("v.run", run, from, to)
	rows, err := s.db.Query(`SELECT `+effCols+` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE `+where+` ORDER BY v.start_ms DESC, v.run DESC, v.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EffVisit
	for rows.Next() {
		e, err := scanEff(rows, fe)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EffVisitByID returns one visit with the owner's marks applied.
func (s *Store) EffVisitByID(run, id string) (EffVisit, bool, error) {
	fe, err := s.Feeder()
	if err != nil {
		return EffVisit{}, false, err
	}
	e, err := scanEff(s.db.QueryRow(`SELECT `+effCols+` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run=? AND v.id=?`, run, id), fe)
	if errors.Is(err, sql.ErrNoRows) {
		return EffVisit{}, false, nil
	}
	if err != nil {
		return EffVisit{}, false, err
	}
	return e, true, nil
}

// LiveSpan returns the times of the first and last visit of any live run; ok
// is false when there are none.
func (s *Store) LiveSpan() (first, last time.Time, ok bool, err error) {
	var a, b sql.NullInt64
	if err = s.db.QueryRow(`SELECT MIN(start_ms), MAX(start_ms) FROM visits WHERE run IN `+liveRuns).Scan(&a, &b); err != nil {
		return
	}
	if !a.Valid {
		return
	}
	return fromMS(a.Int64), fromMS(b.Int64), true, nil
}

// LiveRunCount is how many live runs there are.
func (s *Store) LiveRunCount() (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE mode='live'`).Scan(&n)
	return
}

// LooseTracksIn lists tracks in no visit that started in [from, to): of one
// run, or with run "" of every live run.
func (s *Store) LooseTracksIn(run string, from, to time.Time) ([]TrackRow, error) {
	if run != "" {
		return s.LooseTracks(run, from, to)
	}
	return s.tracksWhere(`run IN `+liveRuns+` AND visit_id IS NULL AND start_ms>=? AND start_ms<?`, ms(from), ms(to))
}

// LooseCount counts what LooseTracksIn would list.
func (s *Store) LooseCount(run string, from, to time.Time) (n int, err error) {
	q := `SELECT COUNT(*) FROM tracks WHERE visit_id IS NULL AND start_ms>=? AND start_ms<? AND `
	if run != "" {
		err = s.db.QueryRow(q+`run=?`, ms(from), ms(to), run).Scan(&n)
	} else {
		err = s.db.QueryRow(q+`run IN `+liveRuns, ms(from), ms(to)).Scan(&n)
	}
	return
}

// CandidatesOf returns a visit's guesses over all its sightings: each species
// once, with the best probability any sighting gave it, best first.
func (s *Store) CandidatesOf(run, id string) ([]core.Candidate, error) {
	rows, err := s.db.Query(`SELECT candidates FROM tracks WHERE run=? AND visit_id=?`, run, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	best := map[string]float64{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var cs []core.Candidate
		if json.Unmarshal([]byte(raw), &cs) != nil {
			continue
		}
		for _, c := range cs {
			if c.ID != "" && c.P > best[c.ID] {
				best[c.ID] = c.P
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]core.Candidate, 0, len(best))
	for id, p := range best {
		out = append(out, core.Candidate{ID: id, P: p})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].P != out[j].P {
			return out[i].P > out[j].P
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// WaitNamed is a species the program named at the feeder that has no answer
// yet: its visits are shown in the day, but not counted.
type WaitNamed struct {
	Species     string
	Visits      int
	MaxCount    int
	First, Last time.Time
	BestP       float64
	Pictures    []WaitPicture // the best few, best first
}

// WaitPicture is a picture of a visit and where to find the visit.
type WaitPicture struct {
	Ref  VisitRef
	File string
	P    float64
}

// WaitingNamed lists the species that wait for a feeder answer, most visits
// first. Only unmarked visits of live runs count towards a species.
//
// It is asked for on every page (the number beside Check), so it must not read
// every visit: after a year there are 180,000. It first finds the species that
// have visits and no answer, going from one species to the next through the
// index, and then counts the visits of those few alone.
func (s *Store) WaitingNamed(pictures int) ([]WaitNamed, error) {
	rows, err := s.db.Query(`WITH RECURSIVE each(sp) AS (
			SELECT MIN(species) FROM visits WHERE species>''
			UNION ALL
			SELECT (SELECT MIN(species) FROM visits WHERE species>each.sp) FROM each WHERE each.sp IS NOT NULL)
		SELECT sp FROM each WHERE sp IS NOT NULL AND sp NOT IN (SELECT species FROM feeder)`)
	if err != nil {
		return nil, err
	}
	var waiting []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		waiting = append(waiting, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var out []WaitNamed
	for _, id := range waiting {
		w := WaitNamed{Species: id}
		var a, b int64
		err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(v.count),0), COALESCE(MIN(v.start_ms),0), COALESCE(MAX(v.end_ms),0), COALESCE(MAX(v.p),0)
			FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
			WHERE v.species=? AND v.run IN `+liveRuns+` AND `+noAnswer, id).Scan(&w.Visits, &w.MaxCount, &a, &b, &w.BestP)
		if err != nil {
			return nil, err
		}
		if w.Visits == 0 {
			continue // only in replays, or every visit has a mark
		}
		w.First, w.Last = fromMS(a), fromMS(b)
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Visits != out[j].Visits {
			return out[i].Visits > out[j].Visits
		}
		return out[i].Species < out[j].Species
	})
	for i := range out {
		prows, err := s.db.Query(`SELECT v.run, v.id, v.best_file, v.p FROM visits v
			LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
			WHERE v.run IN `+liveRuns+` AND v.species=? AND `+noAnswer+` AND v.best_file<>''
			ORDER BY v.p DESC, v.start_ms DESC LIMIT ?`, out[i].Species, pictures)
		if err != nil {
			return nil, err
		}
		for prows.Next() {
			var p WaitPicture
			if err := prows.Scan(&p.Ref.Run, &p.Ref.ID, &p.File, &p.P); err != nil {
				prows.Close()
				return nil, err
			}
			out[i].Pictures = append(out[i].Pictures, p)
		}
		if err := prows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
