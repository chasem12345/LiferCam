package store

// Reading the live runs for a summary of some days. Which visits count is
// decided by the same rule as everywhere else (effective, review.go).

import (
	"database/sql"
	"time"
)

// EachVisitIn calls fn for every visit of a live run that started in
// [from, to), with the owner's marks and answers applied: counted says it
// counts for its species, and Species is "" for a bird with no name. fn must not
// use the store.
func (s *Store) EachVisitIn(from, to time.Time, fn func(v Counted, counted bool)) error {
	fe, err := s.Feeder()
	if err != nil {
		return err
	}
	where, args := visitScope("v.run", "", from, to)
	rows, err := s.db.Query(`SELECT `+leanCols+` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id WHERE `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanLean(rows, fe)
		if err != nil {
			return err
		}
		fn(Counted{Species: e.Species, Start: e.Start, End: e.End}, e.Counted)
	}
	return rows.Err()
}

// Span is a species' counted visits over some time: how many, and when the
// first and the newest started.
type Span struct {
	Visits      int
	First, Last time.Time
}

// CountedSpans sums the counted visits of the live runs that started before to,
// species by species: all of them, and apart those that started at from or
// later. The database does the summing: whether a visit counts depends only on
// the name the program gave, the owner's mark and the name in the mark, so it is
// asked for one row for each of those (and for each side of from) and the rule
// is applied to the row.
func (s *Store) CountedSpans(from, to time.Time) (all, since map[string]Span, err error) {
	fe, err := s.Feeder()
	if err != nil {
		return nil, nil, err
	}
	where, args := visitScope("v.run", "", time.Time{}, to)
	rows, err := s.db.Query(`SELECT v.species, m.verdict, COALESCE(m.species,''), v.start_ms>=?, COUNT(*), MIN(v.start_ms), MAX(v.start_ms)
		FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id WHERE `+where+` GROUP BY 1, 2, 3, 4`,
		append([]any{ms(from)}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	all, since = map[string]Span{}, map[string]Span{}
	add := addSpan
	for rows.Next() {
		var v VisitRow
		var verdict sql.NullString
		var marked string
		var later bool
		var n int
		var first, last int64
		if err := rows.Scan(&v.Species, &verdict, &marked, &later, &n, &first, &last); err != nil {
			return nil, nil, err
		}
		var m *Mark
		if verdict.Valid {
			m = &Mark{Verdict: verdict.String, Species: marked}
		}
		e := effective(v, m, fe)
		if !e.Counted {
			continue
		}
		add(all, e.Species, n, fromMS(first), fromMS(last))
		if later {
			add(since, e.Species, n, fromMS(first), fromMS(last))
		}
	}
	return all, since, rows.Err()
}

// addSpan adds n visits from a to b to a species' span.
func addSpan(m map[string]Span, id string, n int, a, b time.Time) {
	sp := m[id]
	if sp.Visits == 0 || a.Before(sp.First) {
		sp.First = a
	}
	if sp.Visits == 0 || b.After(sp.Last) {
		sp.Last = b
	}
	sp.Visits += n
	m[id] = sp
}

// EachWatched calls fn with a time from every quarter of an hour of [from, to)
// in which a live run recorded a visit of any kind. That is enough to tell the
// days apart in any time zone, and far less to read than every visit.
func (s *Store) EachWatched(from, to time.Time, fn func(time.Time)) error {
	where, args := visitScope("v.run", "", from, to)
	rows, err := s.db.Query(`SELECT MIN(v.start_ms) FROM visits v WHERE `+where+` GROUP BY v.start_ms/900000`, args...)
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

// The + before run in the two queries of heard keeps SQLite on the index by
// time; by itself it goes through the table run by run, hundreds of them, for
// every morning asked about.

// HeardBetween lists the species a live run heard at any moment from from to
// to, each with when the first such run of sound started: counted detections
// only (heard.go).
func (s *Store) HeardBetween(from, to time.Time) (map[string]time.Time, error) {
	rows, err := s.db.Query(`SELECT v.species, MIN(v.start_ms) FROM heard v
		WHERE v.start_ms>=? AND v.start_ms<=? AND v.end_ms>=? AND `+heardCounts+` AND +v.run IN `+liveRuns+` GROUP BY +v.species`,
		ms(from.Add(-longestHeard)), ms(to), ms(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = fromMS(at)
	}
	return out, rows.Err()
}

// HeardAny says whether a live run heard any bird in a stretch of sound that
// started in [from, to).
func (s *Store) HeardAny(from, to time.Time) (bool, error) {
	var found bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM heard WHERE start_ms>=? AND start_ms<? AND held=0 AND +run IN `+liveRuns+`)`,
		ms(from), ms(to)).Scan(&found)
	return found, err
}
