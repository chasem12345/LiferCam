package store

// The visits of the Kept page: each species' first and newest counted visit,
// and the visits the owner keeps for good.

import "slices"

// Shelved is one species' first and newest counted visit in the live runs. A
// species with one visit has it as both.
type Shelved struct {
	Species       string
	First, Newest EffVisit
}

// Shelf returns every species with a counted visit, in no particular order. The
// visits are the ones clearing never takes from (firstAndNewest).
func (s *Store) Shelf() ([]Shelved, error) {
	ends, fe, err := s.speciesEndsOf()
	if err != nil || len(ends) == 0 {
		return nil, err
	}
	// One statement for all: there are some hundreds of species to read.
	st, err := s.db.Prepare(`SELECT ` + effCols + ` FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run=? AND v.id=?`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	out := make([]Shelved, 0, len(ends))
	for species, e := range ends {
		sh := Shelved{Species: species}
		for _, end := range []struct {
			ref VisitRef
			to  *EffVisit
		}{{e.first.ref, &sh.First}, {e.newest.ref, &sh.Newest}} {
			if *end.to, err = scanEff(st.QueryRow(end.ref.Run, end.ref.ID), fe); err != nil {
				return nil, err
			}
		}
		out = append(out, sh)
	}
	return out, nil
}

// KeptVisits returns the visits the owner keeps for good, newest first, of any
// run.
func (s *Store) KeptVisits() ([]EffVisit, error) {
	fe, err := s.Feeder()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT ` + effCols + ` FROM kept k
		CROSS JOIN visits v ON v.run=k.run AND v.id=k.visit_id
		LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id`)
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
	slices.SortFunc(out, func(a, b EffVisit) int {
		return endVisit{ref: VisitRef{b.Run, b.ID}, start: b.Start}.compare(endVisit{ref: VisitRef{a.Run, a.ID}, start: a.Start})
	})
	return out, rows.Err()
}
