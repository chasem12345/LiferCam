package store

// Visits that lose nothing to clearing. Two kinds: those the owner kept for
// good (the kept table, apart from the visit so that saving a visit again does
// not lose it), and the first and newest counted visit of each species, which
// are worked out each time something is about to be cleared.

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// SetKept keeps a visit for good, or stops keeping it. ErrNoVisit means there
// is no such visit to keep.
func (s *Store) SetKept(run, id string, keep bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !keep {
		_, err := s.db.Exec(`DELETE FROM kept WHERE run=? AND visit_id=?`, run, id)
		return err
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM visits WHERE run=? AND id=?`, run, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNoVisit
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO kept (run, visit_id, at_ms) VALUES (?,?,?)`, run, id, ms(now()))
	return err
}

// Kept returns every visit the owner keeps for good.
func (s *Store) Kept() (map[VisitRef]bool, error) {
	out := map[VisitRef]bool{}
	return out, s.addKept(out)
}

func (s *Store) addKept(to map[VisitRef]bool) error {
	rows, err := s.db.Query(`SELECT run, visit_id FROM kept`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r VisitRef
		if err := rows.Scan(&r.Run, &r.ID); err != nil {
			return err
		}
		to[r] = true
	}
	return rows.Err()
}

// firstAndNewest returns, for every species, its first and its newest counted
// visit in the live runs. Which visits count is the rule of effective, the one
// the Feeder list goes by. A visit counts only when it is marked or its species
// has a yes (see review.go), so two readings find them all: every marked visit
// once, and then, for each species with a yes, only as far into its visits as
// the first one that counts, from either end.
func (s *Store) firstAndNewest() (map[VisitRef]bool, error) {
	ends, _, err := s.speciesEndsOf()
	if err != nil {
		return nil, err
	}
	out := make(map[VisitRef]bool, 2*len(ends))
	for _, e := range ends {
		out[e.first.ref], out[e.newest.ref] = true, true
	}
	return out, nil
}

// speciesEndsOf is firstAndNewest by species, with the feeder's answers it went
// by.
func (s *Store) speciesEndsOf() (map[string]*speciesEnds, map[string]FeederRow, error) {
	fe, err := s.Feeder()
	if err != nil {
		return nil, nil, err
	}
	ends := map[string]*speciesEnds{}
	see := func(v endVisit) {
		e := ends[v.species]
		if e == nil {
			ends[v.species] = &speciesEnds{v, v}
			return
		}
		if v.before(e.first) {
			e.first = v
		}
		if e.newest.before(v) {
			e.newest = v
		}
	}

	where, args := visitScope("v.run", "", time.Time{}, time.Time{})
	rows, err := s.db.Query(`SELECT v.run, v.id, `+leanCols+` FROM marks m CROSS JOIN visits v ON v.run=m.run AND v.id=m.visit_id
		WHERE `+where, args...)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		v, counted, err := scanEnd(rows, fe)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		if counted {
			see(v)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, nil, err
	}

	// The two queries are made once: there are some hundreds of species to ask
	// them for.
	src := speciesSources("-")[0] // the visits the program named so
	where, args = scoped("-", "", time.Time{}, time.Time{})
	for _, order := range []string{` ORDER BY v.start_ms, v.run, v.id DESC`, ` ORDER BY v.start_ms DESC, v.run DESC, v.id`} {
		st, err := s.db.Prepare(`SELECT v.run, v.id, ` + leanCols + ` FROM ` + src.from + ` WHERE ` + src.where + ` AND ` + where + order)
		if err != nil {
			return nil, nil, err
		}
		defer st.Close()
		for species, f := range fe {
			if f.Answer != AnswerYes {
				continue
			}
			rows, err := st.Query(append([]any{species}, args...)...)
			if err != nil {
				return nil, nil, err
			}
			for rows.Next() {
				v, counted, err := scanEnd(rows, fe)
				if err != nil {
					rows.Close()
					return nil, nil, err
				}
				if counted && v.species == species {
					see(v)
					break
				}
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return nil, nil, err
			}
		}
	}

	return ends, fe, nil
}

// endVisit is a counted visit, as far as finding the first and newest needs it.
type endVisit struct {
	ref     VisitRef
	species string
	start   time.Time
}

type speciesEnds struct{ first, newest endVisit }

// before orders visits by start, and those of one moment as the page lists them
// (read backwards).
func (a endVisit) before(b endVisit) bool { return a.compare(b) < 0 }

func (a endVisit) compare(b endVisit) int {
	if c := a.start.Compare(b.start); c != 0 {
		return c
	}
	if c := strings.Compare(a.ref.Run, b.ref.Run); c != 0 {
		return c
	}
	return strings.Compare(b.ref.ID, a.ref.ID)
}

// scanEnd reads a visit's run and id and then the lean columns.
func scanEnd(rows *sql.Rows, fe map[string]FeederRow) (endVisit, bool, error) {
	var v endVisit
	e, err := scanLean(refScanner{rows, &v.ref}, fe)
	v.species, v.start = e.Species, e.Start
	return v, e.Counted, err
}

// refScanner reads a visit's run and id in front of the lean columns.
type refScanner struct {
	rows *sql.Rows
	ref  *VisitRef
}

func (r refScanner) Scan(dest ...any) error {
	return r.rows.Scan(append([]any{&r.ref.Run, &r.ref.ID}, dest...)...)
}

// protected is the set of visits that lose nothing to clearing, remembered
// through one pass of clearing.
type protected struct{ set map[VisitRef]bool }

// filter returns the items whose visit is not protected. The remembered set
// only ever spares work: before anything is chosen for deleting it is worked
// out again, so an answer or a newer visit that came meanwhile is seen. The
// caller holds the writers' lock until the deleting is done.
func filter[T any](s *Store, p *protected, items []T, visit func(T) VisitRef) ([]T, error) {
	drop := func(in []T) []T {
		return slices.DeleteFunc(slices.Clone(in), func(x T) bool { return p.set[visit(x)] })
	}
	if len(items) == 0 || p.set != nil && len(drop(items)) == 0 {
		return nil, nil
	}
	set, err := s.firstAndNewest()
	if err != nil {
		return nil, err
	}
	if err := s.addKept(set); err != nil {
		return nil, err
	}
	p.set = set
	return drop(items), nil
}
