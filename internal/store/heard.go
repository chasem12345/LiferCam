package store

// Birds heard: one row for each run of sound in which a species was heard
// (internal/sound). Only a live run listens. The rows are tiny and nothing
// clears them; sound.go has each run's recording and the owner's mark.
//
// A row of a live run is a heard DETECTION, as a visit is a seen one, unless it
// is held back (Held), the owner marked it "not this bird", or its species is
// answered "never" at the feeder. A detection COUNTS when its species is
// answered "yes" at the feeder. Until then it waits, as a named visit of a
// species with no answer does, and the species waits on the Check page
// (WaitingHeard).

import (
	"database/sql"
	"errors"
	"sort"
	"time"
)

// Heard is one species heard in one unbroken stretch of sound.
type Heard struct {
	Camera     string
	Species    string
	Start, End time.Time
	P          float64 // the best of its windows
	Windows    int
	// Held marks a run that does not count yet: one window of a species that
	// is unlikely here (sound.OneOff). It is in no list or number. A second
	// hearing saves it again without the mark.
	Held bool
}

// HeardSpecies is how often a species was heard, and from when to when.
type HeardSpecies struct {
	Species     string
	Times       int
	First, Last time.Time // the start of the first run, the end of the last
	// Counted says the species is answered yes, so these count; otherwise they
	// wait for the owner's yes.
	Counted bool
}

// The conditions on a row v of heard: that it is a detection, and that it
// counts. Both leave the run to the caller.
const (
	heardDetection = `v.not_bird_ms=0 AND v.held=0 AND v.species NOT IN (SELECT species FROM feeder WHERE answer='never')`
	heardCounts    = `v.not_bird_ms=0 AND v.held=0 AND v.species IN (SELECT species FROM feeder WHERE answer='yes')`
)

// SaveHeard records runs heard during a run of the program. A run saved again
// keeps its row, and with it its recording and the owner's mark.
func (s *Store) SaveHeard(run string, heard []Heard) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, h := range heard {
		if _, err := tx.Exec(`INSERT INTO heard (run, camera, species, start_ms, end_ms, p, windows, held) VALUES (?,?,?,?,?,?,?,?)
			ON CONFLICT (run, camera, species, start_ms) DO UPDATE SET end_ms=excluded.end_ms, p=excluded.p, windows=excluded.windows, held=excluded.held`,
			run, h.Camera, h.Species, ms(h.Start), ms(h.End), h.P, h.Windows, h.Held); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HeardIn sums up the detections, species by species, in the runs of sound that
// started in [from, to): of one run, or with run "" of every live run. A zero
// from or to leaves that side open. The species heard most often is first.
// Species still waiting for a yes are in, with Counted false.
func (s *Store) HeardIn(run string, from, to time.Time) ([]HeardSpecies, error) {
	where, args := visitScope("v.run", run, from, to)
	return s.heard(where, args...)
}

// HeardOf is how often one species was heard in the live runs (its
// detections); ok is false when it never was.
func (s *Store) HeardOf(species string) (h HeardSpecies, ok bool, err error) {
	out, err := s.heard(`v.species=? AND v.run IN `+liveRuns, species)
	if err != nil || len(out) == 0 {
		return HeardSpecies{}, false, err
	}
	return out[0], true, nil
}

func (s *Store) heard(where string, args ...any) ([]HeardSpecies, error) {
	rows, err := s.db.Query(`SELECT v.species, COUNT(*), MIN(v.start_ms), MAX(v.end_ms),
		COALESCE((SELECT f.answer FROM feeder f WHERE f.species=v.species),'')='yes'
		FROM heard v WHERE `+heardDetection+` AND `+where+
		` GROUP BY v.species ORDER BY COUNT(*) DESC, MAX(v.end_ms) DESC, v.species`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeardSpecies
	for rows.Next() {
		var h HeardSpecies
		var first, last int64
		if err := rows.Scan(&h.Species, &h.Times, &first, &last, &h.Counted); err != nil {
			return nil, err
		}
		h.First, h.Last = fromMS(first), fromMS(last)
		out = append(out, h)
	}
	return out, rows.Err()
}

// longestHeard is far longer than any run of sound can be expected to be. It
// only lets HeardNear use the index on the start.
const longestHeard = 6 * time.Hour

// HeardNear lists the species a camera heard in a live run at any moment from
// from to to, in the order first heard: its detections.
func (s *Store) HeardNear(camera string, from, to time.Time) ([]string, error) {
	rows, err := s.db.Query(`SELECT v.species FROM heard v WHERE v.camera=? AND v.start_ms>=? AND v.start_ms<=? AND v.end_ms>=? AND `+heardDetection+` AND v.run IN `+liveRuns+`
		GROUP BY v.species ORDER BY MIN(v.start_ms), v.species`, camera, ms(from.Add(-longestHeard)), ms(to), ms(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LastHeard is when the newest detection of any live run started.
func (s *Store) LastHeard() (last time.Time, ok bool, err error) {
	var a sql.NullInt64
	if err = s.db.QueryRow(`SELECT MAX(v.start_ms) FROM heard v WHERE ` + heardDetection + ` AND v.run IN ` + liveRuns).Scan(&a); err != nil || !a.Valid {
		return
	}
	return fromMS(a.Int64), true, nil
}

// EachHeard calls fn for every counted detection of a live run that started in
// [from, to), with its species, start and end. A zero from or to leaves that
// side open. fn must not use the store.
func (s *Store) EachHeard(from, to time.Time, fn func(Counted)) error {
	// The + keeps SQLite on the index by time, as in summary.go.
	where, args := visitScope("+v.run", "", from, to)
	rows, err := s.db.Query(`SELECT v.species, v.start_ms, v.end_ms FROM heard v WHERE `+heardCounts+` AND `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c Counted
		var at, end int64
		if err := rows.Scan(&c.Species, &at, &end); err != nil {
			return err
		}
		c.Start, c.End = fromMS(at), fromMS(end)
		fn(c)
	}
	return rows.Err()
}

// EachHeardStart calls fn with the start of every detection of a live run that
// started in [from, to), counted or not: the heard side of EachStart, for the
// days watched. fn must not use the store.
func (s *Store) EachHeardStart(from, to time.Time, fn func(time.Time)) error {
	where, args := visitScope("+v.run", "", from, to)
	rows, err := s.db.Query(`SELECT v.start_ms FROM heard v WHERE `+heardDetection+` AND `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return err
		}
		fn(fromMS(at))
	}
	return rows.Err()
}

// HeardStarts calls fn with the start of each counted detection of a species in
// the live runs.
func (s *Store) HeardStarts(species string, fn func(time.Time)) error {
	rows, err := s.db.Query(`SELECT v.start_ms FROM heard v WHERE `+heardCounts+` AND v.species=? AND v.run IN `+liveRuns, species)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return err
		}
		fn(fromMS(at))
	}
	return rows.Err()
}

// LastHeardBefore is the start of the species' newest counted detection that
// started before the time given, of one run or with run "" of every live run;
// ok is false when there is none.
func (s *Store) LastHeardBefore(run, species string, before time.Time) (last time.Time, ok bool, err error) {
	where, args := visitScope("+v.run", run, time.Time{}, before)
	var n int64
	err = s.db.QueryRow(`SELECT v.start_ms FROM heard v WHERE v.species=? AND `+heardCounts+` AND `+where+
		` ORDER BY v.start_ms DESC LIMIT 1`, append([]any{species}, args...)...).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return fromMS(n), true, nil
}

// LastDetectedBefore is when the species last counted, seen or heard, before
// the time given: the start of its newest counted visit or detection. It is
// the rule of "back after so many days".
func (s *Store) LastDetectedBefore(run, species string, before time.Time) (last time.Time, ok bool, err error) {
	seen, okSeen, err := s.LastCountedBefore(run, species, before)
	if err != nil {
		return time.Time{}, false, err
	}
	heard, okHeard, err := s.LastHeardBefore(run, species, before)
	if err != nil {
		return time.Time{}, false, err
	}
	switch {
	case okSeen && okHeard && heard.After(seen), !okSeen && okHeard:
		return heard, true, nil
	}
	return seen, okSeen, nil
}

// HeardSpans sums the counted detections of the live runs that started before
// to, species by species: all of them, and apart those that started at from
// or later. It is CountedSpans for what was heard; Visits holds the times heard.
func (s *Store) HeardSpans(from, to time.Time) (all, since map[string]Span, err error) {
	where, args := visitScope("+v.run", "", time.Time{}, to)
	rows, err := s.db.Query(`SELECT v.species, v.start_ms>=?, COUNT(*), MIN(v.start_ms), MAX(v.start_ms) FROM heard v
		WHERE `+heardCounts+` AND `+where+` GROUP BY 1, 2`, append([]any{ms(from)}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	all, since = map[string]Span{}, map[string]Span{}
	for rows.Next() {
		var id string
		var later bool
		var n int
		var first, last int64
		if err := rows.Scan(&id, &later, &n, &first, &last); err != nil {
			return nil, nil, err
		}
		addSpan(all, id, n, fromMS(first), fromMS(last))
		if later {
			addSpan(since, id, n, fromMS(first), fromMS(last))
		}
	}
	return all, since, rows.Err()
}

// ---- waiting for a yes ----

// WaitHeard is a species heard with no feeder answer yet: its detections are
// shown, but not counted, until the owner says yes on the Check page.
type WaitHeard struct {
	Species     string
	Times       int
	First, Last time.Time
	BestP       float64
	Sounds      []HeardRun // the best few that still have their recording, best first
}

// WaitingHeard lists the species heard in the live runs that have no feeder
// answer, the most often heard first, each with up to sounds of its best
// recordings.
//
// It is asked for on every page, as WaitingNamed is, so it goes from one
// species to the next through the index instead of reading every row.
func (s *Store) WaitingHeard(sounds int) ([]WaitHeard, error) {
	rows, err := s.db.Query(`WITH RECURSIVE each(sp) AS (
			SELECT MIN(species) FROM heard
			UNION ALL
			SELECT (SELECT MIN(species) FROM heard WHERE species>each.sp) FROM each WHERE each.sp IS NOT NULL)
		SELECT sp FROM each WHERE sp IS NOT NULL AND sp NOT IN (SELECT species FROM feeder)`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var out []WaitHeard
	for _, id := range ids {
		w := WaitHeard{Species: id}
		var a, b int64
		err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(MIN(v.start_ms),0), COALESCE(MAX(v.end_ms),0), COALESCE(MAX(v.p),0)
			FROM heard v WHERE v.species=? AND v.not_bird_ms=0 AND v.held=0 AND v.run IN `+liveRuns, id).Scan(&w.Times, &a, &b, &w.BestP)
		if err != nil {
			return nil, err
		}
		if w.Times == 0 {
			continue // only held or taken out
		}
		w.First, w.Last = fromMS(a), fromMS(b)
		if sounds > 0 {
			if w.Sounds, err = s.heardRuns(`v.species=? AND v.sound_file<>'' AND v.not_bird_ms=0 AND v.held=0 AND v.run IN `+liveRuns+`
				ORDER BY v.p DESC, v.start_ms DESC LIMIT ?`, id, sounds); err != nil {
				return nil, err
			}
		}
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Times != out[j].Times {
			return out[i].Times > out[j].Times
		}
		return out[i].Species < out[j].Species
	})
	return out, nil
}

// onceHeardYes names the one-time step of AnswerHeardOnce.
const onceHeardYes = "heard-yes"

// AnswerHeardOnce is done once in a database's life, at the first start of the
// version that counts birds heard. Before it a bird heard made nothing to check
// and counted nowhere; now a species first heard waits for the owner's yes. So
// that an update does not hand the owner every species heard so far to check,
// each species already heard (a detection of a live run) with no answer is
// answered yes. ran says it was done now; n is how many it answered. A new
// database has nothing to answer and is marked done all the same, so that
// species heard later wait as they should.
func (s *Store) AnswerHeardOnce() (n int, ran bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	res, err := tx.Exec(`INSERT OR IGNORE INTO once (name, at_ms) VALUES (?,?)`, onceHeardYes, ms(now()))
	if err != nil {
		return 0, false, err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return 0, false, nil // done before
	}
	rows, err := tx.Query(`SELECT DISTINCT v.species FROM heard v WHERE ` + heardDetection + ` AND v.run IN ` + liveRuns +
		` AND v.species NOT IN (SELECT species FROM feeder)`)
	if err != nil {
		return 0, false, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, false, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, false, err
	}
	for _, id := range ids {
		if !validSpecies(id) {
			continue
		}
		if err := setFeeder(tx, id, AnswerYes); err != nil {
			return 0, false, err
		}
		n++
	}
	return n, true, tx.Commit()
}
