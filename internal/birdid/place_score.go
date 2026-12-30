package birdid

// The place maths: how a country's species list and its monthly record counts
// (LiferList's "region counts") change what a bird is named.
//
// This file is a port of LiferCull's internal/liferlist/score.go (Renormalise,
// RenormaliseWeighted, Tables and SuggestFull), which is itself a port of
// LiferList's own `renormalise` and `renormaliseWeighted`. It must stay in step
// with them: the two programs have to name the same bird the same way. The
// arithmetic is float64 throughout and keeps the original's order of operations
// and order of summation. Only the parts after the sum are left out (the 0.50
// floor, the three-decimal rounding and the cut to five): LiferCam has its own
// floor (NameMin) and its own top N.
//
// Rules that keep it exact:
//   - JavaScript Maps iterate in insertion order, so every map whose order
//     matters (the groups, the feeds) is a slice of keys plus a lookup map. No
//     Go map is ranged over where the order could change a sum or the output.
//   - A product that is added to something is converted with float64(...) so
//     the compiler can never fuse it into a multiply-add (FMA).
//   - `!(x > 0)` keeps its NaN behaviour; it is never written as `x <= 0`.

import (
	"math"
	"sort"
	"strconv"
)

// The constants of LiferList's bird-id.ts (same values, same meaning).
const (
	// PlaceMonthAlpha: the weight is (f + EPS) ^ ALPHA, f = records / N.
	PlaceMonthAlpha = 0.25
	PlaceMonthEps   = 0.000001
	// PlaceMonthPoolInner: inside a genus the pooled score is split by p x soft ^ INNER.
	PlaceMonthPoolInner = 0.75
	// The back-off share: soft = fSM + STATE_YEAR x fSY + COUNTRY_YEAR x fCY + FLOOR.
	PlaceMonthSoftStateYear   = 0.1
	PlaceMonthSoftCountryYear = 0.01
	PlaceMonthSoftFloor       = 0.000000001
	// RegionMinSpecies: a country with fewer species ids than this has "no list".
	RegionMinSpecies = 50
)

// Table is one frequency table: N is every record in it, Records the records of
// each species by taxon id. A nil *Table means "no table".
type Table struct {
	N       float64
	Records map[string]float64
}

// Pool is what pooling look-alikes needs besides the month table. A nil *Pool
// means no pooling.
type Pool struct {
	// Genus is the first word of the scientific name, by taxon id. A species
	// missing from it is a group of its own.
	Genus       map[string]string
	StateYear   *Table
	CountryYear *Table
}

// Renormalise masks the candidates to the allowed ones and renormalises:
// p'(i) = p(i) / (S + tail), S = sum of p of the kept, tail = max(0, 1 - sum of
// p of all). Order is kept. The result is empty (nil) when nothing is allowed or
// S + tail is not above 0. It is unrounded.
func Renormalise(candidates []Candidate, allowed func(id string) bool) []Candidate {
	var total float64
	for _, c := range candidates {
		total += c.P
	}
	tail := math.Max(0, 1-total)
	var kept []Candidate
	for _, c := range candidates {
		if allowed(c.ID) {
			kept = append(kept, c)
		}
	}
	var s float64
	for _, c := range kept {
		s += c.P
	}
	d := s + tail
	if len(kept) == 0 || !(d > 0) {
		return nil
	}
	out := make([]Candidate, len(kept))
	for i, c := range kept {
		out[i] = Candidate{ID: c.ID, P: c.P / d}
	}
	return out
}

func share(t *Table, id string) float64 {
	if t != nil && t.N > 0 {
		return t.Records[id] / t.N
	}
	return 0
}

type member struct {
	i    int
	id   string
	f    float64
	part float64
}

type group struct {
	p       float64
	f       float64
	members []member
}

// RenormaliseWeighted is Renormalise with each kept candidate weighted by how
// commonly its species is recorded in the table (w = (f + EPS) ^ ALPHA, f =
// records / N), and, with a pool, look-alikes of one genus pooled. With no table
// (nil, or N not above 0) it IS Renormalise. Best p' first; equal p' keep the
// stored order. Unrounded.
func RenormaliseWeighted(candidates []Candidate, allowed func(id string) bool, table *Table, pool *Pool) []Candidate {
	if table == nil || !(table.N > 0) {
		return Renormalise(candidates, allowed)
	}
	var total float64
	for _, c := range candidates {
		total += c.P
	}
	tail := math.Max(0, 1-total)
	var kept []Candidate
	for _, c := range candidates {
		if allowed(c.ID) {
			kept = append(kept, c)
		}
	}
	tailTerm := math.Pow(PlaceMonthEps, PlaceMonthAlpha)

	if pool != nil {
		cy := pool.CountryYear
		var keys []string // first-insertion order of the JS Map
		groups := map[string]*group{}
		for i, c := range kept {
			f := share(table, c.ID)
			// soft = f + SY x fSY + CY x fCY + FLOOR, left to right, no fused multiply-add.
			soft := f
			sy := float64(PlaceMonthSoftStateYear * share(pool.StateYear, c.ID))
			soft = soft + sy
			cyTerm := float64(PlaceMonthSoftCountryYear * share(cy, c.ID))
			soft = soft + cyTerm
			soft = soft + PlaceMonthSoftFloor
			genus, hasGenus := pool.Genus[c.ID]
			// Alone: no genus, or no usable share in the country's all-year table
			// (unknown, not zero). `!(x ?? 0)` is true for missing, 0 and NaN.
			unknown := false
			if cy == nil || !(cy.N > 0) {
				unknown = true
			} else {
				r := cy.Records[c.ID]
				if r == 0 || math.IsNaN(r) {
					unknown = true
				}
			}
			key := genus
			if !hasGenus || unknown {
				// Cannot equal a genus word (it holds a NUL) nor another's index.
				key = "\x00" + strconv.Itoa(i)
			}
			g := groups[key]
			if g == nil {
				g = &group{}
				groups[key] = g
				keys = append(keys, key)
			}
			g.p += c.P
			g.f += f
			part := float64(c.P * math.Pow(soft, PlaceMonthPoolInner))
			g.members = append(g.members, member{i: i, id: c.ID, f: f, part: part})
		}
		// Feed from the top: a not-allowed candidate that outranks every kept one
		// adds its p to its genus group's P only.
		bestAllowed := 0.0
		for _, c := range kept {
			if c.P > bestAllowed {
				bestAllowed = c.P
			}
		}
		var feedKeys []string
		feeds := map[string]float64{}
		for _, c := range candidates {
			if allowed(c.ID) || !(c.P > bestAllowed) {
				continue
			}
			genus, ok := pool.Genus[c.ID]
			if ok {
				if _, seen := feeds[genus]; !seen {
					feedKeys = append(feedKeys, genus)
				}
				feeds[genus] = feeds[genus] + c.P
			}
		}
		for _, genus := range feedKeys {
			if g := groups[genus]; g != nil {
				g.p += feeds[genus]
			}
		}
		type scoredItem struct {
			i  int
			id string
			w  float64
		}
		var scored []scoredItem
		for _, key := range keys {
			g := groups[key]
			var sum float64
			for _, m := range g.members {
				sum += m.part
			}
			grp := float64(g.p * math.Pow(g.f+PlaceMonthEps, PlaceMonthAlpha))
			for _, m := range g.members {
				var frac float64
				if sum > 0 {
					frac = m.part / sum
				} else {
					frac = 1 / float64(len(g.members))
				}
				scored = append(scored, scoredItem{i: m.i, id: m.id, w: float64(grp * frac)})
			}
		}
		var s float64
		for _, c := range scored {
			s += c.w
		}
		tt := float64(tail * tailTerm)
		d := s + tt
		if len(kept) == 0 || !(d > 0) {
			return nil
		}
		// Restore the stored order before the stable sort (the groups gather members).
		sort.Slice(scored, func(a, b int) bool { return scored[a].i < scored[b].i })
		out := make([]Candidate, len(scored))
		for k, c := range scored {
			out[k] = Candidate{ID: c.id, P: c.w / d}
		}
		sort.SliceStable(out, func(a, b int) bool { return out[a].P > out[b].P })
		return out
	}

	type wItem struct {
		id string
		w  float64
	}
	weighted := make([]wItem, len(kept))
	for i, c := range kept {
		f := table.Records[c.ID] / table.N
		base := f + PlaceMonthEps
		weighted[i] = wItem{id: c.ID, w: float64(c.P * math.Pow(base, PlaceMonthAlpha))}
	}
	var s float64
	for _, c := range weighted {
		s += c.w
	}
	tt := float64(tail * tailTerm)
	d := s + tt
	if len(kept) == 0 || !(d > 0) {
		return nil
	}
	out := make([]Candidate, len(weighted))
	for i, c := range weighted {
		out[i] = Candidate{ID: c.id, P: c.w / d}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].P > out[b].P })
	return out
}

// Tables is what SuggestFull needs to choose between the plain, weighted and
// pooled sum.
type Tables struct {
	// List is the country's species list (taxon ids). HasList false, or fewer
	// than RegionMinSpecies entries, means "no list": nothing is masked.
	List    map[string]bool
	HasList bool
	// StateMonth is the state's table for the month, else nil.
	StateMonth *Table
	// CountryMonth is the country's table for the month, else nil.
	CountryMonth *Table
	// StateYear and CountryYear are the all-year tables (month 0).
	StateYear   *Table
	CountryYear *Table
	// Genus is the first word of the scientific name by taxon id; nil = no pooling.
	Genus map[string]string
}

// SuggestFull turns the model's candidates (the global top 50, each already
// Round4) into the place-adjusted list, as LiferList's wireList does for a box,
// without the floor, the rounding and the cut: the sum (mask, table choice,
// pooling) as RenormaliseWeighted gives it, unrounded, best first. t nil, or
// without a usable list, means no mask, no table and no pool: the plain
// Renormalise. The month and pooling tables are only ever used together with a
// list, as in LiferList.
//
// weighted is true only when a month table was used (N above 0).
func SuggestFull(candidates []Candidate, t *Tables) (kept []Candidate, weighted bool) {
	allowed, table, pool := t.choose()
	kept = RenormaliseWeighted(candidates, allowed, table, pool)
	weighted = table != nil && table.N > 0
	return kept, weighted
}

// choose picks the mask, the month table and the pool the way LiferList does
// (region.ts): with a usable list the list masks, the state's month table is
// used, else the country's, and with a genus map the look-alikes are pooled
// (the state's all-year table standing in with the country's when there is
// none). Without a usable list there is no mask, no table and no pool.
func (t *Tables) choose() (allowed func(id string) bool, table *Table, pool *Pool) {
	allowed = func(string) bool { return true }
	if t == nil || !t.HasList || len(t.List) < RegionMinSpecies {
		return allowed, nil, nil
	}
	list := t.List
	allowed = func(id string) bool { return list[id] }
	table = t.StateMonth
	if table == nil {
		table = t.CountryMonth
	}
	if table != nil && t.Genus != nil {
		stateYear := t.StateYear
		if stateYear == nil {
			stateYear = t.CountryYear
		}
		pool = &Pool{Genus: t.Genus, StateYear: stateYear, CountryYear: t.CountryYear}
	}
	return allowed, table, pool
}
