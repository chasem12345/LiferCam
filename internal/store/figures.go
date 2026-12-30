package store

import (
	"database/sql"
	"slices"
	"strings"
	"time"
)

// Reading visits for figures: how many, when, and of what. A year holds far
// too many visits to build each one in full, so these read only the columns the
// counting rule needs and hand them to the same rule EffVisits uses (effective).
// run, from and to mean what they mean for EffVisits.
//
// With a species, only two sets of visits can end up under its name: those the
// program named so, and those the owner renamed to it. Both are found by index
// (speciesSources), and the rule then says which of them really count.

// Counted is a counted visit, as far as figures need it.
type Counted struct {
	Species    string
	Start, End time.Time
}

const leanCols = `v.species, v.start_ms, v.end_ms, m.verdict, COALESCE(m.species,'')`

// speciesSource is one way to find the visits that may be of a species.
type speciesSource struct {
	from, where string
	args        []any
}

func speciesSources(species string) []speciesSource {
	if species == "" {
		return []speciesSource{{from: `visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id`, where: `1`}}
	}
	return []speciesSource{
		// named so by the program (marked or not)
		{`visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id`, `v.species=?`, []any{species}},
		// named otherwise by the program, and so by the owner
		{`marks m CROSS JOIN visits v ON v.run=m.run AND v.id=m.visit_id`, `m.species=? AND v.species<>?`, []any{species, species}},
	}
}

// scoped is visitScope for a source: with a species the run must not steer the
// choice of index.
func scoped(species, run string, from, to time.Time) (string, []any) {
	if species == "" {
		return visitScope("v.run", run, from, to)
	}
	return visitScope("+v.run", run, from, to)
}

func scanLean(rows interface{ Scan(...any) error }, fe map[string]FeederRow) (EffVisit, error) {
	var v VisitRow
	var st, en int64
	var verdict sql.NullString
	var msp string
	if err := rows.Scan(&v.Species, &st, &en, &verdict, &msp); err != nil {
		return EffVisit{}, err
	}
	v.Start, v.End = fromMS(st), fromMS(en)
	var m *Mark
	if verdict.Valid {
		m = &Mark{Verdict: verdict.String, Species: msp}
	}
	return effective(v, m, fe), nil
}

// EachCounted calls fn for every counted visit, of one species or with species
// "" of all, in no particular order. fn must not use the store.
func (s *Store) EachCounted(run, species string, from, to time.Time, fn func(Counted)) error {
	fe, err := s.Feeder()
	if err != nil {
		return err
	}
	for _, src := range speciesSources(species) {
		where, args := scoped(species, run, from, to)
		rows, err := s.db.Query(`SELECT `+leanCols+` FROM `+src.from+` WHERE `+src.where+` AND `+where,
			append(slices.Clone(src.args), args...)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			e, err := scanLean(rows, fe)
			if err != nil {
				rows.Close()
				return err
			}
			if e.Counted && (species == "" || e.Species == species) {
				fn(Counted{Species: e.Species, Start: e.Start, End: e.End})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

// EachStart calls fn with the start of every recorded visit, counted or not.
// fn must not use the store.
func (s *Store) EachStart(run string, from, to time.Time, fn func(time.Time)) error {
	where, args := visitScope("v.run", run, from, to)
	rows, err := s.db.Query(`SELECT v.start_ms FROM visits v WHERE `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var st int64
		if err := rows.Scan(&st); err != nil {
			return err
		}
		fn(fromMS(st))
	}
	return rows.Err()
}

// LastCountedBefore returns the start of the newest counted visit of a species
// that started before the time given; ok is false when there is none. It reads
// back only as far as that visit.
func (s *Store) LastCountedBefore(run, species string, before time.Time) (last time.Time, ok bool, err error) {
	if species == "" {
		return last, false, nil
	}
	fe, err := s.Feeder()
	if err != nil {
		return last, false, err
	}
	for _, src := range speciesSources(species) {
		where, args := scoped(species, run, time.Time{}, before)
		rows, err := s.db.Query(`SELECT `+leanCols+` FROM `+src.from+` WHERE `+src.where+` AND `+where+` ORDER BY v.start_ms DESC`,
			append(slices.Clone(src.args), args...)...)
		if err != nil {
			return last, false, err
		}
		for rows.Next() {
			e, err := scanLean(rows, fe)
			if err != nil {
				rows.Close()
				return last, false, err
			}
			if e.Counted && e.Species == species {
				if !ok || e.Start.After(last) {
					last, ok = e.Start, true
				}
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return last, false, err
		}
		if err := rows.Close(); err != nil {
			return last, false, err
		}
	}
	return last, ok, nil
}

// NewestCounted returns the newest counted visits of a species across the live
// runs, at most n, in the order EffVisits lists them.
func (s *Store) NewestCounted(species string, n int) ([]EffVisit, error) {
	if species == "" || n <= 0 {
		return nil, nil
	}
	fe, err := s.Feeder()
	if err != nil {
		return nil, err
	}
	var out []EffVisit
	for _, src := range speciesSources(species) {
		where, args := scoped(species, "", time.Time{}, time.Time{})
		rows, err := s.db.Query(`SELECT `+effCols+` FROM `+src.from+` WHERE `+src.where+` AND `+where+
			` ORDER BY v.start_ms DESC, v.run DESC, v.id`, append(slices.Clone(src.args), args...)...)
		if err != nil {
			return nil, err
		}
		for found := 0; found < n && rows.Next(); {
			e, err := scanEff(rows, fe)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if e.Counted && e.Species == species {
				out = append(out, e)
				found++
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b EffVisit) int {
		if c := b.Start.Compare(a.Start); c != 0 {
			return c
		}
		if c := strings.Compare(b.Run, a.Run); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out[:min(n, len(out))], nil
}

// Seen is one visit of a live run, counted or not, as far as the figures of
// every species at once need it.
type Seen struct {
	Run, ID string
	Counted
	// IsCounted says the visit counts for its species; Species is "" for a bird
	// with no name.
	IsCounted, Closed bool
}

// EachSeen calls fn for every visit of every live run, in no particular order,
// with the owner's marks and answers applied. fn must not use the store.
func (s *Store) EachSeen(fn func(Seen)) error {
	fe, err := s.Feeder()
	if err != nil {
		return err
	}
	rows, err := s.db.Query(`SELECT v.run, v.id, v.closed, ` + leanCols + ` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run IN ` + liveRuns)
	if err != nil {
		return err
	}
	defer rows.Close()
	var seen Seen
	var closed int
	for rows.Next() {
		e, err := scanLean(withFirst{rows, []any{&seen.Run, &seen.ID, &closed}}, fe)
		if err != nil {
			return err
		}
		seen.Species, seen.Start, seen.End = e.Species, e.Start, e.End
		seen.IsCounted, seen.Closed = e.Counted, closed != 0
		fn(seen)
	}
	return rows.Err()
}

// withFirst scans some columns ahead of those the wrapped scan asks for.
type withFirst struct {
	rows  interface{ Scan(...any) error }
	first []any
}

func (w withFirst) Scan(dest ...any) error { return w.rows.Scan(append(w.first, dest...)...) }
