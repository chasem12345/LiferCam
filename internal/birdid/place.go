package birdid

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// CountsTable is one frequency table of a region-counts answer. N is every
// record in it; Records holds only the birds with at least one record, so a
// missing id means 0.
type CountsTable struct {
	Area    string             `json:"area"`
	Month   int                `json:"month"`
	N       float64            `json:"n"`
	Records map[string]float64 `json:"records"`
}

// table turns a wire table into the scoring Table. A table whose N is not above
// 0 does not exist: it becomes nil, so a state table with no records falls back
// to the country's. NaN is also "not above 0".
func (t *CountsTable) table() *Table {
	if t == nil || !(t.N > 0) {
		return nil
	}
	return &Table{N: t.N, Records: t.Records}
}

// Counts is a saved answer of LiferList's region-counts read: how often each
// species is recorded in a country (and maybe a state) around one month.
// Fields it does not know are ignored.
type Counts struct {
	Edition string  `json:"edition"`
	Country string  `json:"country"`
	State   *string `json:"state"` // nil: no state
	Month   int     `json:"month"` // 0 = unknown: the tables are then the all-year ones
	// List is the country's species ids. nil (JSON null) means no list.
	List   []string `json:"list"`
	Tables struct {
		StateMonth   *CountsTable `json:"stateMonth"`
		CountryMonth *CountsTable `json:"countryMonth"`
		StateYear    *CountsTable `json:"stateYear"`
		CountryYear  *CountsTable `json:"countryYear"`
	} `json:"tables"`
}

// ReadCounts reads a region-counts answer from a file. The file may hold the
// answer itself or the copy LiferCull keeps in its cache, which wraps the
// answer as {"etag": ..., "fetched": ..., "body": {...}}. An answer without an
// edition or a country is an error. Error texts never quote the file.
func ReadCounts(path string) (*Counts, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("birdid: the counts file %s cannot be read: %w", path, err)
	}
	var wrap struct {
		Body json.RawMessage `json:"body"`
	}
	if json.Unmarshal(raw, &wrap) == nil && len(bytes.TrimSpace(wrap.Body)) > 0 && bytes.HasPrefix(bytes.TrimSpace(wrap.Body), []byte("{")) {
		raw = wrap.Body
	}
	var c Counts
	if err := json.Unmarshal(raw, &c); err != nil {
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		switch {
		case errors.As(err, &syn):
			return nil, fmt.Errorf("birdid: the counts file %s is not valid JSON (byte %d)", path, syn.Offset)
		case errors.As(err, &typ):
			// typ.Field can hold a species id read from the file, so only a
			// fixed top-level name is quoted.
			top, _, _ := strings.Cut(typ.Field, ".")
			switch top {
			case "edition", "country", "state", "month", "list", "tables":
				return nil, fmt.Errorf("birdid: the counts file %s has a wrong type in field %s (byte %d)", path, top, typ.Offset)
			}
		}
		return nil, fmt.Errorf("birdid: the counts file %s is not a region-counts answer", path)
	}
	if c.Edition == "" || c.Country == "" {
		return nil, fmt.Errorf("birdid: the counts file %s has no edition or no country", path)
	}
	return &c, nil
}

// Usable reports whether the answer has a species list long enough to mask
// with (RegionMinSpecies ids or more). Without one nothing is masked or weighted.
func (c *Counts) Usable() bool { return c != nil && len(c.List) >= RegionMinSpecies }

// Describe says which place and month the answer is for, for a log line.
func (c *Counts) Describe() string {
	if c == nil {
		return "no counts"
	}
	place := c.Country
	if c.State != nil && *c.State != "" {
		place = *c.State
	}
	if c.Month < 1 || c.Month > 12 {
		return place + ", all year"
	}
	return fmt.Sprintf("%s, month %d", place, c.Month)
}

// Place is what naming knows about where the camera is: the species allowed
// (a species list, a counts list, or both) and, when a counts answer is in use,
// the tables that weight and pool the answer. A nil *Place means every species,
// no weighting.
type Place struct {
	counts  *Counts
	allowed *Allowed        // rows allowed by the species list alone; nil = every species
	allow   map[string]bool // ids allowed once the counts list is applied; nil without counts
	tables  *Tables
	n       int

	// Unknown is how many ids of the species list the labels do not know.
	Unknown int
	// Weighted is true when the answer had a month table to weight with.
	Weighted bool
}

// NewPlace puts a species list and a counts answer together. species may be
// empty (every species) and c nil (no counts). If both are given, a species must
// be on both lists. A counts answer with fewer than RegionMinSpecies ids has no
// usable list and is ignored, leaving the species list alone (Active tells).
// names gives the scientific names that species are pooled by genus from; nil
// means no pooling. An answer for another edition than the labels is an error,
// as is a combination that allows no species.
func NewPlace(l *Labels, c *Counts, species []string, names *Names) (*Place, error) {
	p := &Place{}
	var spAllowed map[string]bool
	if len(species) > 0 {
		p.allowed, p.Unknown = l.Allow(species)
		spAllowed = make(map[string]bool, len(species))
		for _, id := range species {
			spAllowed[id] = true
		}
		p.n = p.allowed.Len()
	} else {
		p.n = len(l.IDs)
	}
	if !c.Usable() {
		return p, nil
	}
	if c.Edition != l.Edition {
		return nil, fmt.Errorf("birdid: the counts are for the edition %s but the species labels are %s", c.Edition, l.Edition)
	}
	p.counts = c
	t := &Tables{HasList: true, List: make(map[string]bool, len(c.List))}
	for _, id := range c.List {
		t.List[id] = true
	}
	// Month 0 means the tables are the all-year ones: the list still masks, but
	// nothing is weighted (LiferList has no wording for an all-year answer).
	if c.Month >= 1 && c.Month <= 12 {
		t.StateMonth = c.Tables.StateMonth.table()
		t.CountryMonth = c.Tables.CountryMonth.table()
		t.StateYear = c.Tables.StateYear.table()
		t.CountryYear = c.Tables.CountryYear.table()
		if names != nil {
			t.Genus = make(map[string]string, len(l.IDs))
			for _, id := range l.IDs {
				if g := GenusOf(names.Scientific(id)); g != "" {
					t.Genus[id] = g
				}
			}
		}
	}
	p.tables = t
	p.allow = make(map[string]bool, len(c.List))
	p.n = 0
	for _, id := range l.IDs {
		if t.List[id] && (spAllowed == nil || spAllowed[id]) {
			p.allow[id] = true
			p.n++
		}
	}
	if p.n == 0 {
		return nil, errors.New("birdid: no species are on both the species list and the counts list")
	}
	_, table, _ := t.choose()
	p.Weighted = table != nil
	return p, nil
}

// Recorded reports whether a species has at least one record in the answer's
// state, in any month. known is false when that cannot be told (no counts, no
// state, or no all-year table for the state); recorded is then true, so a
// caller that only asks "never recorded here?" changes nothing.
//
// This is LiferCam's own rule, not part of LiferList's sum: the country's list
// holds every bird ever recorded anywhere in the country, and the weighting
// only makes a bird that was never recorded in the state less likely. A box
// that names birds with nobody watching needs a harder line than that.
func (p *Place) Recorded(id string) (recorded, known bool) {
	if p == nil || p.counts == nil || p.State() == "" {
		return true, false
	}
	t := p.counts.Tables.StateYear.table()
	if t == nil {
		return true, false
	}
	return t.Records[id] > 0, true
}

// MonthShare is a species' share of the records of the answer's state in its
// month: (its records + 1) / all records. The one added record keeps a small
// table from ruling a bird out for good: with a million records a species
// without any has a share of a millionth, with three thousand it has a share
// of one in three thousand. known is false when that cannot be told (no
// counts, no state, an all-year answer, or no table for the state's month).
//
// Like Recorded, this is LiferCam's own and not part of LiferList's sum.
func (p *Place) MonthShare(id string) (share float64, known bool) {
	if p == nil || p.counts == nil || p.tables == nil || p.State() == "" {
		return 0, false
	}
	t := p.tables.StateMonth
	if t == nil || !(t.N > 0) {
		return 0, false
	}
	return (t.Records[id] + 1) / t.N, true
}

// Listed reports whether a species is on the answer's list for its country.
// known is false when there is no list to say; listed is then true.
func (p *Place) Listed(id string) (listed, known bool) {
	if p == nil || p.counts == nil || p.tables == nil {
		return true, false
	}
	return p.tables.List[id], true
}

// State is the state the counts answer is for ("US-OK"), "" when it has none.
func (p *Place) State() string {
	if p == nil || p.counts == nil || p.counts.State == nil {
		return ""
	}
	return *p.counts.State
}

// Active reports whether a counts answer is in use (it had a usable list).
func (p *Place) Active() bool { return p != nil && p.counts != nil }

// Len is how many species may be named.
func (p *Place) Len() int {
	if p == nil {
		return 0
	}
	return p.n
}

// Allowed is the plain mask by the species list alone, for NameCrops: nil means
// every species. It is what naming uses when no counts answer is in use.
func (p *Place) Allowed() *Allowed {
	if p == nil {
		return nil
	}
	return p.allowed
}

// Describe is one line for a log: the place and month, how many species are
// allowed and what is done with the counts.
func (p *Place) Describe() string {
	switch {
	case !p.Active():
		return fmt.Sprintf("no usable counts; %d species allowed", p.Len())
	case p.Weighted:
		return fmt.Sprintf("counts for %s: %d species allowed, weighted by how often each is recorded", p.counts.Describe(), p.n)
	}
	return fmt.Sprintf("counts for %s: %d species allowed, no month table to weight with", p.counts.Describe(), p.n)
}

// GenusOf is the genus of a species: the first word of its scientific name, ""
// when the name has no word. A species with no genus is its own group in the
// pool.
func GenusOf(scientific string) string {
	f := strings.Fields(scientific)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// adjust turns the mean probability of every species into the place-adjusted
// candidates: the global top 50 as LiferList stores them, then the mask, the
// weighting and the pooling of SuggestFull, with the species list applied as a
// further mask. Unrounded values are rounded to 4 decimals, best first, at most
// topN. The result is empty when nothing allowed is left.
func (p *Place) adjust(mean []float64, ids []string, topN int) []Candidate {
	// The mask is the place's own (counts list and species list together).
	_, table, pool := p.tables.choose()
	top := TopK(mean, ids)
	kept := RenormaliseWeighted(top, func(id string) bool { return p.allow[id] }, table, pool)
	if len(kept) > topN {
		kept = kept[:topN]
	}
	out := make([]Candidate, len(kept))
	for i, c := range kept {
		out[i] = Candidate{ID: c.ID, P: min(1, Round4(c.P))}
	}
	return out
}

// bestAllowed is the row of the largest value among the species the place
// allows (the first on a tie), -1 when none is.
func (p *Place) bestAllowed(prob []float64, ids []string) int {
	best := -1
	for r, v := range prob {
		if !p.allow[ids[r]] {
			continue
		}
		if best < 0 || v > prob[best] {
			best = r
		}
	}
	return best
}
