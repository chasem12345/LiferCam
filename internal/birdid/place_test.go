package birdid

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bigList is a country list with at least RegionMinSpecies species, containing
// the given ids.
func bigList(in ...string) map[string]bool {
	l := map[string]bool{}
	for i := 0; i < RegionMinSpecies; i++ {
		l[fmt.Sprintf("filler%03d", i)] = true
	}
	for _, id := range in {
		l[id] = true
	}
	return l
}

func peq(t *testing.T, label string, got, want []Candidate) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !pbitsEqual(got, want) {
		t.Errorf("%s: got %v want %v", label, got, want)
	}
}

// Ported from LiferCull's TestSuggestNoList: without a usable list the sum is
// the plain Renormalise, whatever the tables hold.
func TestSuggestNoList(t *testing.T) {
	c := pcs("a", 0.7, "b", 0.2, "c", 0.1)
	want := Renormalise(c, all)
	for name, tb := range map[string]*Tables{
		"nil tables":                  nil,
		"empty":                       {},
		"month tables without a list": {StateMonth: tbl(100, map[string]float64{"a": 1}), CountryMonth: tbl(100, nil), Genus: map[string]string{"a": "G"}},
		"list not flagged":            {List: bigList("a", "b", "c"), StateMonth: tbl(100, map[string]float64{"a": 1})},
		"list under the minimum":      {HasList: true, List: map[string]bool{"a": true}, StateMonth: tbl(100, map[string]float64{"a": 1})},
	} {
		got, weighted := SuggestFull(c, tb)
		if weighted {
			t.Errorf("%s: weighted", name)
		}
		peq(t, name, got, want)
	}
	got, _ := SuggestFull(pcs("zz", 0.9), nil)
	psameIDs(t, got, "zz")
}

// Ported from TestSuggestListOnly and TestSuggestMaskDropsUnlisted.
func TestSuggestListOnly(t *testing.T) {
	c := pcs("a", 0.6, "b", 0.3, "c", 0.1)
	list := bigList("a", "c")
	got, weighted := SuggestFull(c, &Tables{HasList: true, List: list})
	if weighted {
		t.Error("weighted without a month table")
	}
	peq(t, "list only", got, Renormalise(c, func(id string) bool { return list[id] }))
	psameIDs(t, got, "a", "c")
}

// Ported from TestSuggestMonthTableChoice: the state's month table wins, then
// the country's; with neither (or an empty one) the sum is plain.
func TestSuggestMonthTableChoice(t *testing.T) {
	c := pcs("a", 0.6, "b", 0.4)
	list := bigList("a", "b")
	allow := func(id string) bool { return list[id] }
	state := tbl(1000, map[string]float64{"a": 1, "b": 500})
	country := tbl(1000, map[string]float64{"a": 500, "b": 1})
	got, weighted := SuggestFull(c, &Tables{HasList: true, List: list, StateMonth: state, CountryMonth: country})
	if !weighted {
		t.Error("state: not weighted")
	}
	peq(t, "state", got, RenormaliseWeighted(c, allow, state, nil))
	got, weighted = SuggestFull(c, &Tables{HasList: true, List: list, CountryMonth: country})
	if !weighted {
		t.Error("country: not weighted")
	}
	peq(t, "country", got, RenormaliseWeighted(c, allow, country, nil))
	got, weighted = SuggestFull(c, &Tables{HasList: true, List: list, StateYear: state, CountryYear: country, Genus: map[string]string{"a": "G"}})
	if weighted {
		t.Error("none: weighted")
	}
	peq(t, "none", got, Renormalise(c, allow))
	got, weighted = SuggestFull(c, &Tables{HasList: true, List: list, StateMonth: tbl(0, nil)})
	if weighted {
		t.Error("n=0: weighted")
	}
	peq(t, "n=0", got, Renormalise(c, allow))
}

// Ported from TestSuggestPoolChoice.
func TestSuggestPoolChoice(t *testing.T) {
	c := pcs("a", 0.5, "b", 0.3, "c", 0.2)
	list := bigList("a", "b", "c")
	allow := func(id string) bool { return list[id] }
	month := tbl(1000, map[string]float64{"a": 1, "b": 100, "c": 50})
	sy := tbl(5000, map[string]float64{"a": 40, "b": 10, "c": 5})
	cy := tbl(90000, map[string]float64{"a": 400, "b": 100, "c": 50})
	genus := map[string]string{"a": "G", "b": "G", "c": "H"}

	got, weighted := SuggestFull(c, &Tables{HasList: true, List: list, StateMonth: month, StateYear: sy, CountryYear: cy, Genus: genus})
	if !weighted {
		t.Error("pooled: not weighted")
	}
	peq(t, "pool", got, RenormaliseWeighted(c, allow, month, &Pool{Genus: genus, StateYear: sy, CountryYear: cy}))

	got, _ = SuggestFull(c, &Tables{HasList: true, List: list, StateMonth: month, CountryYear: cy, Genus: genus})
	peq(t, "state year falls back", got, RenormaliseWeighted(c, allow, month, &Pool{Genus: genus, StateYear: cy, CountryYear: cy}))

	got, _ = SuggestFull(c, &Tables{HasList: true, List: list, CountryMonth: month, StateYear: sy, CountryYear: cy, Genus: genus})
	peq(t, "country month pool", got, RenormaliseWeighted(c, allow, month, &Pool{Genus: genus, StateYear: sy, CountryYear: cy}))

	got, _ = SuggestFull(c, &Tables{HasList: true, List: list, StateMonth: month, StateYear: sy, CountryYear: cy})
	peq(t, "no genus", got, RenormaliseWeighted(c, allow, month, nil))

	a := RenormaliseWeighted(c, allow, month, &Pool{Genus: genus, StateYear: sy, CountryYear: cy})
	b := RenormaliseWeighted(c, allow, month, nil)
	if pbitsEqual(a, b) {
		t.Error("test data does not tell pool from no pool")
	}
}

// Ported from TestSuggestNoListEqualsPlainSumEvenWithTables.
func TestSuggestNoListEqualsPlainSumEvenWithTables(t *testing.T) {
	c := pcs("a", 0.45, "b", 0.40, "c", 0.1)
	tabs := &Tables{StateMonth: tbl(1000, map[string]float64{"a": 1, "b": 900}), CountryYear: tbl(1000, nil), Genus: map[string]string{"a": "G", "b": "G"}}
	full, weighted := SuggestFull(c, tabs)
	if weighted || !pbitsEqual(full, Renormalise(c, all)) {
		t.Errorf("weighted %v full %v", weighted, full)
	}
}

// Ported from TestRegionMinSpeciesBoundary: 50 ids mask, 49 do not.
func TestRegionMinSpeciesBoundary(t *testing.T) {
	list := func(n int) map[string]bool {
		m := map[string]bool{}
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("id%02d", i)] = true
		}
		return m
	}
	c := pcs("zz", 0.9) // not on any of the lists
	if got, _ := SuggestFull(c, &Tables{HasList: true, List: list(50)}); len(got) != 0 {
		t.Errorf("a list of exactly 50 ids must mask: %v", got)
	}
	got, _ := SuggestFull(c, &Tables{HasList: true, List: list(49)})
	if len(got) != 1 || got[0].ID != "zz" {
		t.Errorf("a list of 49 ids is no list, nothing is masked: %v", got)
	}
}

// ---- counts file and place ----

// countsDoc is a small region-counts answer: 60 species s00..s59 on the list,
// "state" tables for s00..s03 (genus G for s00 and s01, H for the others).
func countsDoc(month int, state string, withTables bool) map[string]any {
	var list []string
	for i := 0; i < 60; i++ {
		list = append(list, fmt.Sprintf("s%02d", i))
	}
	doc := map[string]any{
		"edition": "v2026", "country": "US", "month": month, "list": list,
		"release": map[string]any{"counts": "2026-11-28T15:57:41Z"}, "credit": map[string]any{"x": 1},
		"somethingNew": []int{1, 2},
	}
	if state != "" {
		doc["state"] = state
	} else {
		doc["state"] = nil
	}
	if withTables {
		sm := map[string]any{"area": "US-OK", "month": month, "n": 1000, "records": map[string]float64{"s00": 1, "s01": 400, "s02": 50}}
		cm := map[string]any{"area": "US", "month": month, "n": 5000, "records": map[string]float64{"s00": 900, "s01": 2, "s02": 50}}
		doc["tables"] = map[string]any{
			"stateMonth":   map[string]any{"n": 0, "records": map[string]float64{}}, // empty: falls back
			"countryMonth": cm, "stateYear": nil, "countryYear": sm,
		}
	}
	return doc
}

func writeJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "counts.json")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadCounts(t *testing.T) {
	c, err := ReadCounts(writeJSON(t, countsDoc(11, "", true)))
	if err != nil {
		t.Fatal(err)
	}
	if c.Edition != "v2026" || c.Country != "US" || c.Month != 11 || c.State != nil || len(c.List) != 60 || !c.Usable() {
		t.Errorf("read %+v", c)
	}
	if got := c.Describe(); got != "US, month 11" {
		t.Errorf("describe %q", got)
	}
	// The wrapper LiferCull's cache writes holds the same answer under "body".
	w, err := ReadCounts(writeJSON(t, map[string]any{"etag": "x", "fetched": "2026-12-01T01:22:02Z", "body": countsDoc(5, "US-OK", false)}))
	if err != nil {
		t.Fatal(err)
	}
	if w.Month != 5 || w.State == nil || *w.State != "US-OK" || w.Describe() != "US-OK, month 5" {
		t.Errorf("wrapped %+v", w)
	}
	if d := (&Counts{Country: "US"}).Describe(); d != "US, all year" {
		t.Errorf("month 0 describes as %q", d)
	}
}

func TestRecordedInTheState(t *testing.T) {
	state := "US-OK"
	year := &CountsTable{Area: state, N: 100, Records: map[string]float64{"s00": 3, "s01": 0}}
	c := &Counts{Edition: "v2026", Country: "US", State: &state, Month: 12}
	c.Tables.StateYear = year
	p := &Place{counts: c}
	for id, want := range map[string]bool{"s00": true, "s01": false, "s02": false} {
		if got, known := p.Recorded(id); !known || got != want {
			t.Errorf("%s: recorded %v known %v, want %v and known", id, got, known, want)
		}
	}
	if p.State() != "US-OK" {
		t.Errorf("state %q", p.State())
	}
	// Nothing can be said without a state, without the state's all-year table,
	// with an empty one, or without counts at all: every bird then passes.
	noState := &Counts{Edition: "v2026", Country: "US"}
	noState.Tables.StateYear = year
	noTable := &Counts{Edition: "v2026", Country: "US", State: &state}
	empty := &Counts{Edition: "v2026", Country: "US", State: &state}
	empty.Tables.StateYear = &CountsTable{N: 0}
	var none *Place
	for name, q := range map[string]*Place{"no state": {counts: noState}, "no table": {counts: noTable}, "empty table": {counts: empty}, "no counts": {}, "nil": none} {
		if got, known := q.Recorded("s02"); known || !got {
			t.Errorf("%s: recorded %v known %v, want true and not known", name, got, known)
		}
	}
	if none.State() != "" || (&Place{counts: noState}).State() != "" {
		t.Error("a place without a state must have the state \"\"")
	}
}

func TestReadCountsErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o644)
		return p
	}
	for name, body := range map[string]string{
		"syntax":    `{"edition": `,
		"noedition": `{"country":"US"}`,
		"nocountry": `{"edition":"v2026"}`,
		"wrongtype": `{"edition":"v2026","country":"US","month":"avibase-SECRET"}`,
		"tabletype": `{"edition":"v2026","country":"US","tables":{"stateMonth":{"n":"avibase-SECRET"}}}`,
	} {
		_, err := ReadCounts(write(name, body))
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the error quotes the file: %v", name, err)
		}
	}
	if _, err := ReadCounts(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a missing file is not an error")
	}
}

func testLabels(n int) *Labels {
	l := &Labels{Edition: "v2026"}
	for i := 0; i < n; i++ {
		l.IDs = append(l.IDs, fmt.Sprintf("s%02d", i))
	}
	return l
}

// names with s00 and s01 in one genus.
func testNames() *Names {
	return &Names{birds: map[string]Name{
		"s00": {Scientific: "Nannus troglodytes"}, "s01": {Scientific: "Nannus hiemalis"},
		"s02": {Scientific: "Cistothorus palustris"},
	}}
}

// The place's mask: counts list, species list, and both together.
func TestNewPlaceMask(t *testing.T) {
	l := testLabels(80) // s60..s79 are known to the labels but not on the counts list
	c, err := ReadCounts(writeJSON(t, countsDoc(11, "", true)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlace(l, c, nil, testNames())
	if err != nil {
		t.Fatal(err)
	}
	if !p.Active() || p.Len() != 60 || !p.Weighted || p.Allowed() != nil {
		t.Errorf("counts alone: active %v len %d weighted %v allowed %v", p.Active(), p.Len(), p.Weighted, p.Allowed())
	}
	// Both lists: a species must be on both. s10..s19 and s70 (not on the counts list).
	var sp []string
	for i := 10; i < 20; i++ {
		sp = append(sp, fmt.Sprintf("s%02d", i))
	}
	sp = append(sp, "s70", "unknown-id")
	p, err = NewPlace(l, c, sp, testNames())
	if err != nil {
		t.Fatal(err)
	}
	if p.Len() != 10 || p.Unknown != 1 || p.allow["s70"] || !p.allow["s15"] {
		t.Errorf("intersection: len %d unknown %d", p.Len(), p.Unknown)
	}
	// No overlap: an error, not an empty mask.
	if _, err := NewPlace(l, c, []string{"s70", "s71"}, nil); err == nil {
		t.Error("no overlap: no error")
	}
	// The wrong edition is refused.
	c2 := *c
	c2.Edition = "v2027"
	if _, err := NewPlace(l, &c2, nil, nil); err == nil {
		t.Error("wrong edition: no error")
	}
}

// A counts file with fewer than 50 ids has no usable list: the species list
// alone applies, exactly as without counts.
func TestNewPlaceShortListFallsBack(t *testing.T) {
	l := testLabels(80)
	doc := countsDoc(11, "", true)
	doc["list"] = []string{"s00", "s01", "s02"}
	c, err := ReadCounts(writeJSON(t, doc))
	if err != nil {
		t.Fatal(err)
	}
	if c.Usable() {
		t.Fatal("3 ids are usable")
	}
	sp := []string{"s05", "s06", "s07"}
	p, err := NewPlace(l, c, sp, testNames())
	if err != nil {
		t.Fatal(err)
	}
	if p.Active() || p.Weighted || p.Len() != 3 || p.Allowed().Len() != 3 {
		t.Errorf("active %v weighted %v len %d", p.Active(), p.Weighted, p.Len())
	}
	// Without a species list either: every species.
	p, err = NewPlace(l, c, nil, nil)
	if err != nil || p.Active() || p.Allowed() != nil || p.Len() != 80 {
		t.Errorf("no lists: %v %v len %d", err, p.Active(), p.Len())
	}
	// A nil counts answer and a nil place both mean "nothing changes".
	var np *Place
	if np.Active() || np.Allowed() != nil || np.Len() != 0 {
		t.Error("nil place")
	}
}

// Month 0: the list still masks but nothing is weighted, whatever tables the
// answer carries.
func TestNewPlaceMonthZeroSkipsWeighting(t *testing.T) {
	l := testLabels(80)
	c, err := ReadCounts(writeJSON(t, countsDoc(0, "", true)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlace(l, c, nil, testNames())
	if err != nil {
		t.Fatal(err)
	}
	if !p.Active() || p.Weighted || p.Len() != 60 {
		t.Errorf("active %v weighted %v len %d", p.Active(), p.Weighted, p.Len())
	}
	mean := make([]float64, 80)
	mean[70], mean[0], mean[1] = 0.5, 0.3, 0.1 // s70 is not on the list
	got := p.adjust(mean, l.IDs, 5)
	// Plain Renormalise: S = 0.4, tail = 0.1, so s00 = 0.3/0.5 and s01 = 0.1/0.5.
	if len(got) != 2 || got[0].ID != "s00" || math.Abs(got[0].P-0.6) > 1e-9 || got[1].ID != "s01" || math.Abs(got[1].P-0.2) > 1e-9 {
		t.Errorf("month 0: %v", got)
	}
}

// The state table, when it has records, is used; an empty one falls back to the
// country's (countsDoc has an empty stateMonth, so the country table decides).
func TestNewPlaceStateFallsBackToCountry(t *testing.T) {
	l := testLabels(80)
	c, err := ReadCounts(writeJSON(t, countsDoc(11, "US-OK", true)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlace(l, c, nil, nil) // no names: no pooling, so the PM1 weighting alone
	if err != nil {
		t.Fatal(err)
	}
	if !p.Weighted {
		t.Fatal("not weighted")
	}
	mean := make([]float64, 80)
	mean[0], mean[1] = 0.45, 0.45
	got := p.adjust(mean, l.IDs, 5)
	// The country month table (N 5000: s00 900, s01 2) must be the one used.
	w0 := 0.45 * math.Pow(900.0/5000+PlaceMonthEps, PlaceMonthAlpha)
	w1 := 0.45 * math.Pow(2.0/5000+PlaceMonthEps, PlaceMonthAlpha)
	d := w0 + w1 + 0.1*math.Pow(PlaceMonthEps, PlaceMonthAlpha)
	if len(got) != 2 || got[0].ID != "s00" || math.Abs(got[0].P-Round4(w0/d)) > 1e-12 || math.Abs(got[1].P-Round4(w1/d)) > 1e-12 {
		t.Errorf("got %v want s00 %.4f s01 %.4f", got, w0/d, w1/d)
	}
	// With a state table that has records, that one wins instead.
	doc := countsDoc(11, "US-OK", true)
	doc["tables"].(map[string]any)["stateMonth"] = map[string]any{"n": 1000, "records": map[string]float64{"s00": 1, "s01": 400}}
	c, _ = ReadCounts(writeJSON(t, doc))
	p, _ = NewPlace(l, c, nil, nil)
	got = p.adjust(mean, l.IDs, 5)
	if len(got) != 2 || got[0].ID != "s01" {
		t.Errorf("state table not used: %v", got)
	}
}

// Genus pooling through NewPlace: s00 and s01 share the genus Nannus, and the
// pooled answer equals RenormaliseWeighted with the same pool built by hand.
func TestPlacePoolsByGenus(t *testing.T) {
	l := testLabels(80)
	c, err := ReadCounts(writeJSON(t, countsDoc(11, "", true)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlace(l, c, nil, testNames())
	if err != nil {
		t.Fatal(err)
	}
	mean := make([]float64, 80)
	mean[0], mean[1], mean[2] = 0.6, 0.2, 0.1
	got := p.adjust(mean, l.IDs, 5)

	cm := tbl(5000, map[string]float64{"s00": 900, "s01": 2, "s02": 50})
	cy := tbl(1000, map[string]float64{"s00": 1, "s01": 400, "s02": 50})
	// No state year table in the answer: the country's stands in for it.
	pool := &Pool{Genus: map[string]string{"s00": "Nannus", "s01": "Nannus", "s02": "Cistothorus"}, StateYear: cy, CountryYear: cy}
	want := RenormaliseWeighted(TopK(mean, l.IDs), func(id string) bool { return p.allow[id] }, cm, pool)
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].P != Round4(want[i].P) {
			t.Errorf("row %d: got %v want %v", i, got[i], want[i])
		}
	}
	// The same table without names (no pooling) gives a different answer, so the
	// test tells pooling from no pooling.
	p2, _ := NewPlace(l, c, nil, nil)
	if plain := p2.adjust(mean, l.IDs, 5); plain[0].P == got[0].P && plain[1].P == got[1].P {
		t.Error("pooling changed nothing in this data")
	}
}

// With the place off, what a bird is named stays what the old mask gave; with
// one crop the new path agrees with LiferCull's maths: top 50, mask, weight.
func TestAdjustMatchesLiferCullForOneCrop(t *testing.T) {
	l := testLabels(80)
	c, err := ReadCounts(writeJSON(t, countsDoc(11, "", true)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlace(l, c, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 70 species with falling probability: the stored list keeps only the top 50.
	mean := make([]float64, 80)
	sum := 0.0
	for i := 0; i < 70; i++ {
		mean[i] = 1 / float64(i+2)
		sum += mean[i]
	}
	for i := range mean {
		mean[i] /= sum
	}
	got := p.adjust(mean, l.IDs, 5)
	tb := &Tables{HasList: true, List: p.tables.List, CountryMonth: p.tables.CountryMonth, CountryYear: p.tables.CountryYear}
	want, weighted := SuggestFull(TopK(mean, l.IDs), tb)
	if !weighted {
		t.Fatal("not weighted")
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].P != math.Min(1, Round4(want[i].P)) {
			t.Errorf("row %d: got %v want %v", i, got[i], want[i])
		}
	}
	if len(got) != 5 {
		t.Errorf("topN: %d", len(got))
	}
}

// The real sample answer LiferCull cached (country US, month 11). Switched on
// by LIFERCAM_COUNTS_SAMPLE=<path to 11.json>.
func TestRealCountsSample(t *testing.T) {
	path := os.Getenv("LIFERCAM_COUNTS_SAMPLE")
	if path == "" {
		t.Skip("LIFERCAM_COUNTS_SAMPLE is not set")
	}
	c, err := ReadCounts(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Country != "US" || c.Month != 11 || c.State != nil || !c.Usable() {
		t.Fatalf("sample: %s, %d ids", c.Describe(), len(c.List))
	}
	if c.Tables.CountryMonth == nil || !(c.Tables.CountryMonth.N > 0) || len(c.Tables.CountryMonth.Records) == 0 {
		t.Fatal("the sample has no country month table")
	}
	// Place with the real list over labels made of the list itself plus extras.
	l := &Labels{Edition: c.Edition, IDs: append([]string{"extra-1", "extra-2"}, c.List...)}
	p, err := NewPlace(l, c, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Weighted || p.Len() != len(c.List) {
		t.Errorf("weighted %v len %d want %d", p.Weighted, p.Len(), len(c.List))
	}
	t.Log(p.Describe())
	// A bird that is not on the list is never named; one that is recorded often
	// beats an equally likely one that is hardly recorded.
	var common, rare string
	var most, least float64 = -1, math.MaxFloat64
	for _, id := range c.List {
		r := c.Tables.CountryMonth.Records[id]
		if r > most {
			most, common = r, id
		}
		if r < least {
			least, rare = r, id
		}
	}
	mean := make([]float64, len(l.IDs))
	idx := map[string]int{}
	for i, id := range l.IDs {
		idx[id] = i
	}
	mean[idx["extra-1"]], mean[idx[rare]], mean[idx[common]] = 0.4, 0.3, 0.3
	got := p.adjust(mean, l.IDs, 5)
	if len(got) != 2 || got[0].ID != common || got[1].ID != rare {
		t.Errorf("got %v, want %s then %s", got, common, rare)
	}
}
