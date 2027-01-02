package store

// Birds heard: one row for each run of sound in which a species was heard
// (internal/sound). Only a live run listens. The rows are tiny and nothing
// clears them; sound.go has each run's recording and the owner's mark, and a
// run marked "not this bird" is left out of everything here. A heard bird is not a visit: it counts in no list of birds seen
// and makes nothing to check.

import (
	"database/sql"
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
}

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

// HeardIn sums up what was heard, species by species, in the runs that started
// in [from, to): of one run, or with run "" of every live run. A zero from or
// to leaves that side open. The species heard most often is first.
func (s *Store) HeardIn(run string, from, to time.Time) ([]HeardSpecies, error) {
	where, args := visitScope("v.run", run, from, to)
	return s.heard(where, args...)
}

// HeardOf is how often one species was heard in the live runs; ok is false
// when it never was.
func (s *Store) HeardOf(species string) (h HeardSpecies, ok bool, err error) {
	out, err := s.heard(`v.species=? AND v.run IN `+liveRuns, species)
	if err != nil || len(out) == 0 {
		return HeardSpecies{}, false, err
	}
	return out[0], true, nil
}

func (s *Store) heard(where string, args ...any) ([]HeardSpecies, error) {
	rows, err := s.db.Query(`SELECT v.species, COUNT(*), MIN(v.start_ms), MAX(v.end_ms) FROM heard v WHERE v.not_bird_ms=0 AND v.held=0 AND `+where+
		` GROUP BY v.species ORDER BY COUNT(*) DESC, MAX(v.end_ms) DESC, v.species`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeardSpecies
	for rows.Next() {
		var h HeardSpecies
		var first, last int64
		if err := rows.Scan(&h.Species, &h.Times, &first, &last); err != nil {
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
// from to to, in the order first heard.
func (s *Store) HeardNear(camera string, from, to time.Time) ([]string, error) {
	rows, err := s.db.Query(`SELECT species FROM heard WHERE camera=? AND start_ms>=? AND start_ms<=? AND end_ms>=? AND not_bird_ms=0 AND held=0 AND run IN `+liveRuns+`
		GROUP BY species ORDER BY MIN(start_ms), species`, camera, ms(from.Add(-longestHeard)), ms(to), ms(from))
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

// LastHeard is when the newest run of sound of any live run started.
func (s *Store) LastHeard() (last time.Time, ok bool, err error) {
	var a sql.NullInt64
	if err = s.db.QueryRow(`SELECT MAX(start_ms) FROM heard WHERE not_bird_ms=0 AND held=0 AND run IN ` + liveRuns).Scan(&a); err != nil || !a.Valid {
		return
	}
	return fromMS(a.Int64), true, nil
}

// EachHeard calls fn with the species and the start of every run of sound of a
// live run that started in [from, to): the runs HeardIn counts. A zero from or
// to leaves that side open. fn must not use the store.
func (s *Store) EachHeard(from, to time.Time, fn func(species string, start time.Time)) error {
	// The + keeps SQLite on the index by time, as in summary.go.
	where, args := visitScope("+v.run", "", from, to)
	rows, err := s.db.Query(`SELECT v.species, v.start_ms FROM heard v WHERE v.not_bird_ms=0 AND v.held=0 AND `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return err
		}
		fn(id, fromMS(at))
	}
	return rows.Err()
}

// HeardStarts calls fn with the start of each run of sound a species was heard
// in, in the live runs: the runs HeardOf counts.
func (s *Store) HeardStarts(species string, fn func(time.Time)) error {
	rows, err := s.db.Query(`SELECT v.start_ms FROM heard v WHERE v.not_bird_ms=0 AND v.held=0 AND v.species=? AND v.run IN `+liveRuns, species)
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
