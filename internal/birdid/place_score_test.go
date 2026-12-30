package birdid

// Ported from LiferCull's internal/liferlist/score_test.go (same inputs, same
// expected numbers), so the two programs provably agree. The LiferList test
// names they were ported from are kept in the comments. Helper names carry a p
// prefix so they cannot clash with the other tests of this package; the
// Round3, Round4, StoredTopK and ShownList tests are left out because those
// pieces are not part of the place maths here.

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"testing"
)

// Tolerances. The TypeScript tests use toBeCloseTo(x, 12), which passes when
// |diff| < 10^-12 / 2; closeTo12 is that. toBeCloseTo(x, 2) is |diff| < 0.005;
// toBeCloseTo(x, 9) is |diff| < 0.5e-9. Where the TypeScript says toBe /
// toEqual the Go test compares exactly. The vectors LiferList will export are
// to be reproduced to 1e-12 (the task's stricter bound; this file's tests are
// already that tight where the TypeScript is).
const (
	tol12 = 0.5e-12
	tol9  = 0.5e-9
	tol2  = 0.005
)

func tbl(n float64, rows map[string]float64) *Table { return &Table{N: n, Records: rows} }

func all(string) bool { return true }

func pcs(pairs ...interface{}) []Candidate {
	var out []Candidate
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, Candidate{ID: pairs[i].(string), P: pairs[i+1].(float64)})
	}
	return out
}

func ids(c []Candidate) []string {
	out := []string{}
	for _, x := range c {
		out = append(out, x.ID)
	}
	return out
}

func pnear(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if !(math.Abs(got-want) < tol) {
		t.Errorf("%s: got %.17g want %.17g (tol %g)", label, got, want, tol)
	}
}

func psameIDs(t *testing.T, got []Candidate, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if g := ids(got); !reflect.DeepEqual(g, want) {
		t.Errorf("ids: got %v want %v", g, want)
	}
}

func pOf(c []Candidate, id string) float64 {
	for _, x := range c {
		if x.ID == id {
			return x.P
		}
	}
	return math.NaN()
}

// nearList mirrors the TS `near` helper: same ids in the same order, p within 1e-12 (strict < 1e-12).
func nearList(t *testing.T, a, b []Candidate) {
	t.Helper()
	if !reflect.DeepEqual(ids(a), ids(b)) {
		t.Fatalf("ids differ: %v vs %v", ids(a), ids(b))
	}
	for i := range a {
		if !(math.Abs(a[i].P-b[i].P) < 1e-12) {
			t.Errorf("p[%d]: %.17g vs %.17g", i, a[i].P, b[i].P)
		}
	}
}

func pbitsEqual(a, b []Candidate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || math.Float64bits(a[i].P) != math.Float64bits(b[i].P) {
			return false
		}
	}
	return true
}

func w(records, n float64) float64 {
	return math.Pow(records/n+PlaceMonthEps, PlaceMonthAlpha)
}

// ---- bird-id.test.ts: renormalise ----

// TS: 'renormalise: masks, keeps the order and divides by kept + tail' (toBeCloseTo 12).
func TestRenormaliseMasksKeepsOrder(t *testing.T) {
	r := Renormalise(pcs("a", 0.5, "b", 0.3, "c", 0.1), func(id string) bool { return id != "b" })
	psameIDs(t, r, "a", "c")
	pnear(t, "a", r[0].P, 0.5/0.7, tol12)
	pnear(t, "c", r[1].P, 0.1/0.7, tol12)
}

// TS: 'renormalise: nothing allowed or nothing stored gives []' (toEqual []).
func TestRenormaliseEmpty(t *testing.T) {
	if got := Renormalise(pcs("a", 0.9), func(string) bool { return false }); len(got) != 0 {
		t.Errorf("nothing allowed: %v", got)
	}
	if got := Renormalise(nil, all); len(got) != 0 {
		t.Errorf("empty input: %v", got)
	}
	if got := Renormalise([]Candidate{}, all); len(got) != 0 {
		t.Errorf("empty slice: %v", got)
	}
}

// TS: 'renormalise: everything allowed leaves p as it was (S + tail = 1)' (toBeCloseTo 12).
func TestRenormaliseEverythingAllowed(t *testing.T) {
	r := Renormalise(pcs("a", 0.6, "b", 0.2), all)
	pnear(t, "a", r[0].P, 0.6, tol12)
	pnear(t, "b", r[1].P, 0.2, tol12)
}

// TS: 'renormalise: rounding that sums past 1 gives a tail of 0, never a negative one' (toEqual: exact).
func TestRenormaliseTailNeverNegative(t *testing.T) {
	r := Renormalise(pcs("a", 0.5001, "b", 0.5001), func(id string) bool { return id == "a" })
	if len(r) != 1 || r[0].ID != "a" || r[0].P != 1 {
		t.Errorf("got %v", r)
	}
}

// TS: "renormalise never overstates: p' of the top is at most its share of the allowed mass" (toBeCloseTo 12).
func TestRenormaliseNeverOverstates(t *testing.T) {
	r := Renormalise(pcs("a", 0.4, "b", 0.4), func(id string) bool { return id == "a" })
	pnear(t, "a", r[0].P, 2.0/3.0, tol12)
}

// ---- place-month.test.ts ----

// TS: 'the constants match the contract' + LP1 'are the measured values' (toBe: exact).
func TestConstants(t *testing.T) {
	if PlaceMonthAlpha != 0.25 || PlaceMonthEps != 0.000001 || PlaceMonthPoolInner != 0.75 ||
		PlaceMonthSoftStateYear != 0.1 || PlaceMonthSoftCountryYear != 0.01 ||
		PlaceMonthSoftFloor != 0.000000001 || RegionMinSpecies != 50 {
		t.Error("a constant changed")
	}
}

// TS: 'no table is renormalise, exactly (null, undefined and an N that is not above 0)' (toEqual: exact).
func TestWeightedNoTableIsRenormalise(t *testing.T) {
	c := pcs("a", 0.5, "b", 0.3, "c", 0.1)
	allow := func(id string) bool { return id != "c" }
	want := Renormalise(c, allow)
	for name, tb := range map[string]*Table{
		"nil": nil, "n0": tbl(0, map[string]float64{"a": 3}), "n-5": tbl(-5, map[string]float64{}),
		"nan": tbl(math.NaN(), map[string]float64{"a": 3}),
	} {
		if !pbitsEqual(RenormaliseWeighted(c, allow, tb, nil), want) {
			t.Errorf("%s: not Renormalise bit for bit", name)
		}
		// LP1 'no table is renormalise, whatever the pool'
		pool := &Pool{Genus: map[string]string{"a": "G", "b": "G"}, StateYear: tbl(1000, nil), CountryYear: tbl(1000, nil)}
		if !pbitsEqual(RenormaliseWeighted(c, allow, tb, pool), want) {
			t.Errorf("%s with pool: not Renormalise bit for bit", name)
		}
	}
}

// TS: 'a hand-worked case: the common bird overtakes the rare one, the tail counts at EPS ^ ALPHA'
// (toBeCloseTo 12 for the formula; toBeCloseTo(0.553, 2) and (0.44, 2) for the by-hand values).
func TestWeightedHandWorked(t *testing.T) {
	got := RenormaliseWeighted(pcs("a", 0.6, "b", 0.3), all, tbl(1000, map[string]float64{"a": 10, "b": 400}), nil)
	d := 0.6*w(10, 1000) + 0.3*w(400, 1000) + 0.1*math.Pow(PlaceMonthEps, PlaceMonthAlpha)
	psameIDs(t, got, "b", "a")
	// The TypeScript writes 1 - 0.9 for the tail as 0.1; the code computes 1-(0.6+0.3), about 0.1 within 1e-16.
	pnear(t, "b", got[0].P, (0.3*w(400, 1000))/d, tol12)
	pnear(t, "a", got[1].P, (0.6*w(10, 1000))/d, tol12)
	pnear(t, "b by hand", got[0].P, 0.553, tol2)
	pnear(t, "a by hand", got[1].P, 0.44, tol2)
}

// TS: 'a species with no row has f = 0: weight EPS ^ ALPHA (about 0.0316)' (toBeCloseTo 12; toBeLessThan 0.05).
func TestWeightedNoRowIsZero(t *testing.T) {
	got := RenormaliseWeighted(pcs("a", 0.5, "z", 0.5), all, tbl(100, map[string]float64{"a": 50}), nil)
	wa := 0.5 * w(50, 100)
	wz := 0.5 * math.Pow(PlaceMonthEps, PlaceMonthAlpha)
	if len(got) != 2 || got[0].ID != "a" {
		t.Fatalf("got %v", got)
	}
	pnear(t, "a", got[0].P, wa/(wa+wz), tol12)
	pnear(t, "z", got[1].P, wz/(wa+wz), tol12)
	if !(got[1].P < 0.05) {
		t.Error("z not below 0.05")
	}
}

// TS: 'the country mask still applies first: a species that is not allowed never comes back' (toEqual).
func TestWeightedMaskFirst(t *testing.T) {
	got := RenormaliseWeighted(pcs("a", 0.5, "b", 0.4), func(s string) bool { return s == "b" }, tbl(100, map[string]float64{"a": 90, "b": 1}), nil)
	psameIDs(t, got, "b")
	if g := RenormaliseWeighted(pcs("a", 0.5), func(string) bool { return false }, tbl(100, map[string]float64{"a": 1}), nil); len(g) != 0 {
		t.Errorf("nothing allowed: %v", g)
	}
	if g := RenormaliseWeighted(nil, all, tbl(100, map[string]float64{"a": 1}), nil); len(g) != 0 {
		t.Errorf("empty: %v", g)
	}
}

// TS: 'equal p-prime keeps the stored order (stable)' (toEqual).
func TestWeightedEqualKeepsStoredOrder(t *testing.T) {
	tb := tbl(100, map[string]float64{"a": 10, "b": 10, "c": 10})
	psameIDs(t, RenormaliseWeighted(pcs("c", 0.2, "a", 0.2, "b", 0.2), all, tb, nil), "c", "a", "b")
}

// TS: 'the order can change: the stored best is not always the weighted best' (toEqual).
func TestWeightedOrderCanChange(t *testing.T) {
	got := RenormaliseWeighted(pcs("rare", 0.5, "common", 0.45), all, tbl(10000, map[string]float64{"rare": 1, "common": 2000}), nil)
	psameIDs(t, got, "common", "rare")
}

// TS: 'the sum of p-prime is at most 1, and exactly S / (S + tail term) with a tail'
// (toBeLessThanOrEqual 1 + 1e-12; toBeCloseTo(1, 12)).
func TestWeightedSumAtMostOne(t *testing.T) {
	tb := tbl(500, map[string]float64{"a": 100, "b": 3})
	for _, c := range [][]Candidate{pcs("a", 0.9, "b", 0.1), pcs("a", 0.2, "b", 0.1), pcs("a", 0.0, "b", 0.3)} {
		var sum float64
		for _, x := range RenormaliseWeighted(c, all, tb, nil) {
			sum += x.P
		}
		if !(sum <= 1+1e-12) {
			t.Errorf("sum %v > 1", sum)
		}
	}
	var sum float64
	for _, x := range RenormaliseWeighted(pcs("a", 0.7, "b", 0.3), all, tb, nil) {
		sum += x.P
	}
	pnear(t, "sum", sum, 1, tol12)
}

// ---- place-month-pool.test.ts ----

// TS: 'renormaliseWeighted with a pool' > 'every species in its own genus, or an empty genus map, equals the no-pool result'
// (the TS `near` helper: |diff| < 1e-12).
func TestPoolOwnGenusEqualsNoPool(t *testing.T) {
	c := pcs("a", 0.5, "b", 0.3, "c", 0.1)
	sm := tbl(1000, map[string]float64{"a": 1, "b": 100, "c": 50})
	plain := RenormaliseWeighted(c, all, sm, nil)
	own := &Pool{Genus: map[string]string{"a": "A", "b": "B", "c": "C"}, StateYear: sm, CountryYear: nil}
	nearList(t, RenormaliseWeighted(c, all, sm, own), plain)
	nearList(t, RenormaliseWeighted(c, all, sm, &Pool{Genus: map[string]string{}, StateYear: sm, CountryYear: sm}), plain)
	nearList(t, RenormaliseWeighted(c, all, sm, nil), plain)
}

// TS: "the owner's Oklahoma wren" > 'Winter Wren first with the pool; Eurasian Wren first without it'
// (toBe / toBeGreaterThan / toBeLessThan: exact comparisons).
func TestPoolOklahomaWrenOrder(t *testing.T) {
	wren, window, pool := wrenData()
	if got := RenormaliseWeighted(wren, all, window, nil); got[0].ID != "eurasian" {
		t.Errorf("without the pool first is %s", got[0].ID)
	}
	got := RenormaliseWeighted(wren, all, window, pool)
	if got[0].ID != "winter" {
		t.Fatalf("with the pool first is %s", got[0].ID)
	}
	if !(got[0].P > 0.85 && got[0].P < 0.93) {
		t.Errorf("winter p %v", got[0].P)
	}
	eur := pOf(got, "eurasian")
	if !(eur > 0.03 && eur < 0.08) {
		t.Errorf("eurasian p %v", eur)
	}
}

func wrenData() ([]Candidate, *Table, *Pool) {
	wren := pcs("eurasian", 0.92, "house", 0.035, "marsh", 0.034, "winter", 0.005, "song", 0.003)
	window := tbl(1093314, map[string]float64{"eurasian": 0, "house": 383, "marsh": 891, "winter": 1953, "song": 15467})
	stateYear := tbl(5181843, map[string]float64{"eurasian": 0, "house": 7666, "marsh": 3067, "winter": 3040, "song": 28744})
	countryYear := tbl(1007773867, map[string]float64{"eurasian": 3669, "house": 5451127, "marsh": 1512418, "winter": 817849, "song": 17473405})
	genus := map[string]string{"eurasian": "Nannus", "house": "Troglodytes", "marsh": "Cistothorus", "winter": "Nannus", "song": "Melospiza"}
	return wren, window, &Pool{Genus: genus, StateYear: stateYear, CountryYear: countryYear}
}

// TS: "the owner's Oklahoma wren" > 'matches the formula worked by hand' (toBeCloseTo 12 on each p; order exact).
func TestPoolOklahomaWrenByHand(t *testing.T) {
	wren, _, pool := wrenData()
	window := tbl(1093314, map[string]float64{"eurasian": 0, "house": 383, "marsh": 891, "winter": 1953, "song": 15467})
	fSM := map[string]float64{"eurasian": 0 / 1093314.0, "house": 383 / 1093314.0, "marsh": 891 / 1093314.0, "winter": 1953 / 1093314.0, "song": 15467 / 1093314.0}
	fSY := map[string]float64{"eurasian": 0 / 5181843.0, "house": 7666 / 5181843.0, "marsh": 3067 / 5181843.0, "winter": 3040 / 5181843.0, "song": 28744 / 5181843.0}
	fCY := map[string]float64{
		"eurasian": 3669 / 1007773867.0, "house": 5451127 / 1007773867.0, "marsh": 1512418 / 1007773867.0,
		"winter": 817849 / 1007773867.0, "song": 17473405 / 1007773867.0,
	}
	soft := func(k string) float64 { return fSM[k] + 0.1*fSY[k] + 0.01*fCY[k] + 0.000000001 }
	partEur := 0.92 * math.Pow(soft("eurasian"), 0.75)
	partWin := 0.005 * math.Pow(soft("winter"), 0.75)
	nannus := 0.925 * math.Pow(fSM["eurasian"]+fSM["winter"]+1e-6, 0.25)
	wEur := nannus * (partEur / (partEur + partWin))
	wWin := nannus * (partWin / (partEur + partWin))
	wHouse := 0.035 * math.Pow(fSM["house"]+1e-6, 0.25)
	wMarsh := 0.034 * math.Pow(fSM["marsh"]+1e-6, 0.25)
	wSong := 0.003 * math.Pow(fSM["song"]+1e-6, 0.25)
	tail := 1 - (0.92 + 0.035 + 0.034 + 0.005 + 0.003)
	d := wEur + wWin + wHouse + wMarsh + wSong + tail*math.Pow(1e-6, 0.25)
	want := map[string]float64{"eurasian": wEur / d, "winter": wWin / d, "house": wHouse / d, "marsh": wMarsh / d, "song": wSong / d}
	got := RenormaliseWeighted(wren, all, window, pool)
	if len(got) != 5 {
		t.Fatalf("len %d", len(got))
	}
	for _, c := range got {
		pnear(t, c.ID, c.P, want[c.ID], tol12)
	}
	var order []string
	for k := range want {
		order = append(order, k)
	}
	sort.SliceStable(order, func(a, b int) bool { return want[order[a]] > want[order[b]] })
	psameIDs(t, got, order...)
}

// TS: 'the soft back-off' > 'a species missing from the state table but in the state or country year gets a share;
// one in none gets the floor' (toBeGreaterThan; toBeCloseTo 9 on the ratios).
func TestPoolSoftBackoff(t *testing.T) {
	c := pcs("x", 0.3, "y", 0.3, "z", 0.3, "k", 0.1)
	genus := map[string]string{"x": "G", "y": "G", "z": "G", "k": "K"}
	window := tbl(10000, map[string]float64{"k": 10})
	pool := &Pool{Genus: genus, StateYear: tbl(100000, map[string]float64{"x": 100}), CountryYear: tbl(10000000, map[string]float64{"x": 1, "y": 10000, "z": 1, "k": 1})}
	got := RenormaliseWeighted(c, all, window, pool)
	if !(pOf(got, "x") > 0 && pOf(got, "y") > 0 && pOf(got, "z") > 0) {
		t.Fatal("a share is not above 0")
	}
	sx := 0.1*(100.0/100000) + 0.01*(1.0/10000000) + 1e-9
	sy := 0.01*(10000.0/10000000) + 1e-9
	sz := 0.01*(1.0/10000000) + 1e-9
	pnear(t, "x/y", pOf(got, "x")/pOf(got, "y"), math.Pow(sx/sy, 0.75), tol9)
	pnear(t, "y/z", pOf(got, "y")/pOf(got, "z"), math.Pow(sy/sz, 0.75), tol9)
	if !(pOf(got, "x") > pOf(got, "y") && pOf(got, "y") > pOf(got, "z")) {
		t.Error("order x > y > z broken")
	}
}

// TS: 'the soft back-off' > 'equal back-off shares: the split follows p alone' (toBe 'x'; toBeCloseTo(2, 9)).
func TestPoolEqualBackoffFollowsP(t *testing.T) {
	genus := map[string]string{"x": "G", "y": "G"}
	got := RenormaliseWeighted(pcs("x", 0.6, "y", 0.3), all, tbl(100, map[string]float64{"other": 5}),
		&Pool{Genus: genus, CountryYear: tbl(1e9, map[string]float64{"x": 1, "y": 1})})
	if got[0].ID != "x" {
		t.Fatal("x not first")
	}
	pnear(t, "ratio", got[0].P/got[1].P, 2, tol9)
}

// TS: 'an unknown genus is a group of its own (two unknown species never share one)' (toBeCloseTo 12; order exact).
func TestPoolUnknownGenusIsAlone(t *testing.T) {
	c := pcs("u1", 0.45, "u2", 0.45)
	tb := tbl(1000, map[string]float64{"u1": 10, "u2": 20})
	got := RenormaliseWeighted(c, all, tb, &Pool{Genus: map[string]string{}})
	nearList(t, got, RenormaliseWeighted(c, all, tb, nil))
}

// TS: 'the country mask applies first: a disallowed congener adds neither its p nor its frequency to the group'
// (toBeCloseTo 12; ids exact).
func TestPoolMaskFirst(t *testing.T) {
	c := pcs("a", 0.5, "gone", 0.4, "b", 0.1)
	genus := map[string]string{"a": "G", "gone": "G", "b": "H"}
	tb := tbl(1000, map[string]float64{"a": 1, "gone": 900, "b": 10})
	got := RenormaliseWeighted(c, func(s string) bool { return s != "gone" }, tb, &Pool{Genus: genus})
	wa := 0.5 * math.Pow(1.0/1000+1e-6, 0.25)
	wb := 0.1 * math.Pow(10.0/1000+1e-6, 0.25)
	d := wa + wb // tail is 0: the stored p sum to 1
	psameIDs(t, got, "a", "b")
	pnear(t, "a", pOf(got, "a"), wa/d, tol12)
	pnear(t, "b", pOf(got, "b"), wb/d, tol12)
}

// TS: 'equal p keep the stored order' (pool version; toEqual).
func TestPoolEqualKeepsStoredOrder(t *testing.T) {
	c := pcs("a", 0.25, "b", 0.25, "c", 0.25, "d", 0.25)
	genus := map[string]string{"a": "G", "b": "H", "c": "G", "d": "H"}
	tb := tbl(100, map[string]float64{"a": 5, "b": 5, "c": 5, "d": 5})
	psameIDs(t, RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, StateYear: tb, CountryYear: tb}), "a", "b", "c", "d")
}

func guardData() (*Table, map[string]string, []Candidate) {
	tb := tbl(1000, map[string]float64{"a": 10, "b": 20, "c": 30, "d": 5})
	genus := map[string]string{"a": "G", "b": "G", "c": "G", "d": "H"}
	return tb, genus, pcs("a", 0.4, "b", 0.3, "c", 0.2, "d", 0.1)
}

// TS: 'guard: no country-year share is unknown, not zero' > 'a species with no country-year row is alone; its
// congeners still pool' (toBeCloseTo 12).
func TestPoolGuardNoRowIsAlone(t *testing.T) {
	tb, genus, c := guardData()
	cy := tbl(1e6, map[string]float64{"a": 100, "b": 200, "d": 50}) // c has no row
	got := RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, CountryYear: cy})
	soft := func(f, fcy float64) float64 { return f + 0.01*fcy + 1e-9 }
	pa := 0.4 * math.Pow(soft(0.01, 1e-4), 0.75)
	pb := 0.3 * math.Pow(soft(0.02, 2e-4), 0.75)
	g := 0.7 * math.Pow(0.03+1e-6, 0.25)
	ww := map[string]float64{
		"a": g * pa / (pa + pb), "b": g * pb / (pa + pb),
		"c": 0.2 * math.Pow(0.03+1e-6, 0.25), "d": 0.1 * math.Pow(0.005+1e-6, 0.25),
	}
	d := ww["a"] + ww["b"] + ww["c"] + ww["d"]
	for _, x := range got {
		pnear(t, x.ID, x.P, ww[x.ID]/d, tol12)
	}
	plain := RenormaliseWeighted(c, all, tb, nil)
	plainC := 0.2 * math.Pow(0.03+1e-6, 0.25)
	plainD := plainC + 0.4*math.Pow(0.01+1e-6, 0.25) + 0.3*math.Pow(0.02+1e-6, 0.25) + 0.1*math.Pow(0.005+1e-6, 0.25)
	pnear(t, "plain c", pOf(plain, "c"), plainC/plainD, tol12)
}

// TS: 'a country-year table with n not above 0, or a zero record, also guards' (toBeCloseTo 12; ids exact).
func TestPoolGuardZeroNOrZeroRecord(t *testing.T) {
	tb, genus, c := guardData()
	plain := RenormaliseWeighted(c, all, tb, nil)
	nearList(t, RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, StateYear: tb, CountryYear: &Table{N: 0, Records: map[string]float64{"a": 5}}}), plain)
	nearList(t, RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, StateYear: tb, CountryYear: tbl(1e6, map[string]float64{"a": 0, "b": 0, "c": 0, "d": 0})}), plain)
}

// TS: 'countryYear null: the whole result equals the no-pool weighting' (ids exact; toBeCloseTo 12).
func TestPoolGuardCountryYearNil(t *testing.T) {
	tb, genus, c := guardData()
	plain := RenormaliseWeighted(c, all, tb, nil)
	nearList(t, RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, StateYear: tb}), plain)
}

func feedData() (map[string]string, *Table, *Table, func(string) bool) {
	genus := map[string]string{"top": "G", "a": "G", "b": "G", "o": "H", "x": "X"}
	cy := tbl(1e6, map[string]float64{"a": 100, "b": 100, "o": 100, "x": 100, "top": 100})
	t := tbl(1000, map[string]float64{"a": 10, "b": 20, "o": 30, "x": 5, "top": 7})
	return genus, cy, t, func(s string) bool { return s != "top" }
}

// TS: 'feed from the top: a look-alike that cannot occur here' > 'its p goes to the allowed congeners only; it is not
// returned' (toBeCloseTo 12; sorted ids exact; sum toBeLessThan 1).
func TestPoolFeedFromTop(t *testing.T) {
	genus, cy, tb, notTop := feedData()
	c := pcs("top", 0.5, "a", 0.2, "b", 0.1, "o", 0.1)
	got := RenormaliseWeighted(c, notTop, tb, &Pool{Genus: genus, CountryYear: cy})
	g := ids(got)
	sort.Strings(g)
	if !reflect.DeepEqual(g, []string{"a", "b", "o"}) {
		t.Fatalf("ids %v", g)
	}
	soft := func(f float64) float64 { return f + 0.01*1e-4 + 1e-9 }
	pa := 0.2 * math.Pow(soft(0.01), 0.75)
	pb := 0.1 * math.Pow(soft(0.02), 0.75)
	gg := 0.8 * math.Pow(0.03+1e-6, 0.25)
	ww := map[string]float64{"a": gg * pa / (pa + pb), "b": gg * pb / (pa + pb), "o": 0.1 * math.Pow(0.03+1e-6, 0.25)}
	tail := 1 - (0.5 + 0.2 + 0.1 + 0.1)
	d := ww["a"] + ww["b"] + ww["o"] + tail*math.Pow(1e-6, 0.25)
	var sum float64
	for _, x := range got {
		pnear(t, x.ID, x.P, ww[x.ID]/d, tol12)
		sum += x.P
	}
	if !(sum < 1) {
		t.Errorf("sum %v", sum)
	}
}

// TS: '... a removed candidate that does not outrank the best kept one feeds nothing' (toBeCloseTo 12).
func TestPoolFeedNotOutranking(t *testing.T) {
	genus, cy, tb, notTop := feedData()
	c := pcs("a", 0.4, "top", 0.3, "b", 0.1, "o", 0.2)
	pool := &Pool{Genus: genus, CountryYear: cy}
	got := RenormaliseWeighted(c, notTop, tb, pool)
	var without []Candidate
	for _, x := range c {
		if x.ID != "top" {
			without = append(without, x)
		}
	}
	wo := RenormaliseWeighted(without, notTop, tb, pool)
	ratio := func(r []Candidate) float64 { return pOf(r, "a") / pOf(r, "b") }
	pnear(t, "ratio vs without", ratio(got), ratio(wo), tol12)
	soft := func(f float64) float64 { return f + 0.01*1e-4 + 1e-9 }
	pa := 0.4 * math.Pow(soft(0.01), 0.75)
	pb := 0.1 * math.Pow(soft(0.02), 0.75)
	pnear(t, "ratio by hand", ratio(got), pa/pb, tol12)
	gg := 0.5 * math.Pow(0.03+1e-6, 0.25)
	wa := gg * pa / (pa + pb)
	wb := gg * pb / (pa + pb)
	woo := 0.2 * math.Pow(0.03+1e-6, 0.25)
	pnear(t, "a", pOf(got, "a"), wa/(wa+wb+woo), tol12)
}

// TS: '... a removed top candidate whose genus has no kept member changes nothing' (toBeCloseTo 12; sorted ids exact).
func TestPoolFeedNoKeptMember(t *testing.T) {
	_, cy, tb, notTop := feedData()
	c := pcs("top", 0.6, "o", 0.2, "x", 0.1)
	g2 := map[string]string{"top": "G", "o": "H", "x": "X"}
	got := RenormaliseWeighted(c, notTop, tb, &Pool{Genus: g2, CountryYear: cy})
	g := ids(got)
	sort.Strings(g)
	if !reflect.DeepEqual(g, []string{"o", "x"}) {
		t.Fatalf("ids %v", g)
	}
	wo := 0.2 * math.Pow(0.03+1e-6, 0.25)
	wx := 0.1 * math.Pow(0.005+1e-6, 0.25)
	d := wo + wx + 0.1*math.Pow(1e-6, 0.25)
	pnear(t, "o", pOf(got, "o"), wo/d, tol12)
	pnear(t, "x", pOf(got, "x"), wx/d, tol12)
}

// TS: '... a removed top candidate does not feed a guarded (alone) congener' (toBeCloseTo 12).
func TestPoolFeedNotToAlone(t *testing.T) {
	genus, _, tb, notTop := feedData()
	cy2 := tbl(1e6, map[string]float64{"b": 100, "top": 100}) // a has no country-year row: alone
	got := RenormaliseWeighted(pcs("top", 0.5, "a", 0.2, "b", 0.1), notTop, tb, &Pool{Genus: genus, CountryYear: cy2})
	wa := 0.2 * math.Pow(0.01+1e-6, 0.25)
	wb := 0.6 * math.Pow(0.02+1e-6, 0.25)
	d := wa + wb + 0.2*math.Pow(1e-6, 0.25)
	pnear(t, "a", pOf(got, "a"), wa/d, tol12)
	pnear(t, "b", pOf(got, "b"), wb/d, tol12)
}

// TS: 'the sum of p is at most 1, and 1 with no tail; nothing allowed is empty' (toBeLessThan 1; toBeCloseTo(1, 12); toEqual []).
func TestPoolSumAtMostOne(t *testing.T) {
	sm := tbl(1000, map[string]float64{"a": 1, "b": 100, "c": 50})
	pool := &Pool{Genus: map[string]string{"a": "G", "b": "G", "c": "H"}, StateYear: sm, CountryYear: sm}
	sum := func(r []Candidate) float64 {
		var s float64
		for _, x := range r {
			s += x.P
		}
		return s
	}
	if !(sum(RenormaliseWeighted(pcs("a", 0.5, "b", 0.3, "c", 0.1), all, sm, pool)) < 1) {
		t.Error("with a tail the sum is not below 1")
	}
	full := pcs("a", 0.5, "b", 0.3, "c", 0.2)
	pnear(t, "no tail", sum(RenormaliseWeighted(full, all, sm, pool)), 1, tol12)
	if g := RenormaliseWeighted(full, func(string) bool { return false }, sm, pool); len(g) != 0 {
		t.Errorf("nothing allowed: %v", g)
	}
}

// ---- additions ----

// A group of one scores exactly p x (f + EPS) ^ ALPHA: pool with every species alone equals the PM1 weighting bit for bit.
func TestGroupOfOneIsPM1BitForBit(t *testing.T) {
	c := pcs("a", 0.5, "b", 0.3, "c", 0.1)
	sm := tbl(1000, map[string]float64{"a": 1, "b": 100, "c": 50})
	pool := &Pool{Genus: map[string]string{"a": "A", "b": "B", "c": "C"}, StateYear: sm, CountryYear: sm}
	if got, want := RenormaliseWeighted(c, all, sm, pool), RenormaliseWeighted(c, all, sm, nil); !pbitsEqual(got, want) {
		t.Errorf("pool of singles %v != no pool %v", got, want)
	}
	// No genus map at all: every candidate alone, also bit for bit.
	if got, want := RenormaliseWeighted(c, all, sm, &Pool{}), RenormaliseWeighted(c, all, sm, nil); !pbitsEqual(got, want) {
		t.Errorf("empty pool %v != no pool %v", got, want)
	}
	// Explicitly: p'(a) = p (f + EPS)^ALPHA / (sum + tail EPS^ALPHA), with the same statements.
	var s float64
	ws := map[string]float64{}
	for _, x := range c {
		f := sm.Records[x.ID] / sm.N
		ww := float64(x.P * math.Pow(f+PlaceMonthEps, PlaceMonthAlpha))
		ws[x.ID] = ww
		s += ww
	}
	tail := math.Max(0, 1-(0.5+0.3+0.1))
	d := s + float64(tail*math.Pow(PlaceMonthEps, PlaceMonthAlpha))
	got := RenormaliseWeighted(c, all, sm, nil)
	for _, x := range got {
		if x.P != ws[x.ID]/d {
			t.Errorf("%s: %.17g != %.17g", x.ID, x.P, ws[x.ID]/d)
		}
	}
}

// With no table the weighted sum IS Renormalise, bit for bit, for a range of inputs.
func TestNoTableEqualsRenormaliseBitForBit(t *testing.T) {
	inputs := [][]Candidate{
		pcs("a", 0.5, "b", 0.3, "c", 0.1), pcs("a", 0.5001, "b", 0.5001), pcs("a", 0.1234, "b", 0.0001),
		pcs("a", 1.0),
	}
	for _, c := range inputs {
		for _, allow := range []func(string) bool{all, func(s string) bool { return s != "a" }, func(string) bool { return false }} {
			if !pbitsEqual(RenormaliseWeighted(c, allow, nil, nil), Renormalise(c, allow)) {
				t.Errorf("differs for %v", c)
			}
		}
	}
}

// Equal p keep the stored order (plain Renormalise has no sort; the weighted sum is a stable sort).
func TestStableOrderOnEqualP(t *testing.T) {
	c := pcs("e", 0.1, "d", 0.1, "c", 0.1, "b", 0.1, "a", 0.1)
	psameIDs(t, Renormalise(c, all), "e", "d", "c", "b", "a")
	tb := tbl(100, map[string]float64{"a": 7, "b": 7, "c": 7, "d": 7, "e": 7})
	psameIDs(t, RenormaliseWeighted(c, all, tb, nil), "e", "d", "c", "b", "a")
	genus := map[string]string{"a": "G", "b": "G", "c": "G", "d": "G", "e": "G"}
	// One shared genus, equal parts: the members come out in group order, restored to stored order, then stable-sorted.
	psameIDs(t, RenormaliseWeighted(c, all, tb, &Pool{Genus: genus, CountryYear: tb, StateYear: tb}), "e", "d", "c", "b", "a")
}

func TestEmptyAndNothingAllowed(t *testing.T) {
	tb := tbl(100, map[string]float64{"a": 1})
	pool := &Pool{Genus: map[string]string{"a": "G"}, CountryYear: tb}
	for _, p := range []*Pool{nil, pool} {
		if g := RenormaliseWeighted(nil, all, tb, p); len(g) != 0 {
			t.Errorf("empty: %v", g)
		}
		if g := RenormaliseWeighted(pcs("a", 0.5), func(string) bool { return false }, tb, p); len(g) != 0 {
			t.Errorf("nothing allowed: %v", g)
		}
	}
	// All p zero and no tail would be d = 0: nothing comes back.
	if g := Renormalise(pcs("a", 0.0), all); len(g) == 0 {
		// d = 0 + tail(1) = 1 > 0: p' = 0 comes back. Documented here so a change is noticed.
		t.Error("a zero-p candidate with a full tail should come back as p 0")
	}
}

// Determinism: the same input 200 times gives identical bits (no map-order dependence).
func TestDeterminism(t *testing.T) {
	var c []Candidate
	genus := map[string]string{}
	sy := map[string]float64{}
	cy := map[string]float64{}
	sm := map[string]float64{}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("s%02d", i)
		c = append(c, Candidate{ID: id, P: Round4(0.9 / float64(i+3))})
		genus[id] = fmt.Sprintf("G%d", i%7)
		sm[id] = float64((i*37)%11 + i%3)
		sy[id] = float64(1000 + i*13)
		cy[id] = float64(100000 + i*997)
	}
	// Some removed candidates that feed (they outrank the best kept one) and some without a genus.
	c = append([]Candidate{{ID: "big1", P: 0.2}, {ID: "big2", P: 0.15}}, c...)
	genus["big1"] = "G3"
	genus["big2"] = "G3"
	genus["big3"] = "G5"
	c = append(c, Candidate{ID: "big3", P: 0.001})
	allow := func(id string) bool { return id != "big1" && id != "big2" }
	pool := &Pool{Genus: genus, StateYear: tbl(1e5, sy), CountryYear: tbl(1e7, cy)}
	tb := tbl(1e4, sm)
	first := RenormaliseWeighted(c, allow, tb, pool)
	if len(first) == 0 {
		t.Fatal("empty first run")
	}
	for i := 0; i < 200; i++ {
		got := RenormaliseWeighted(c, allow, tb, pool)
		if len(got) != len(first) {
			t.Fatalf("run %d length", i)
		}
		for k := range got {
			if got[k].ID != first[k].ID || math.Float64bits(got[k].P) != math.Float64bits(first[k].P) {
				t.Fatalf("run %d differs at %d", i, k)
			}
		}
	}
}

// ---- Stable order pinned (review item 2) ----

// tieData makes 60 candidates with equal p and records (i*7)%5 in a table of N 100,
// so that ties of the weighted sum run through all 60 and the expected order is
// "more records first, then the stored order".
func tieData() ([]Candidate, *Table, []string) {
	var c []Candidate
	recs := map[string]float64{}
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("c%02d", i)
		c = append(c, Candidate{ID: id, P: 0.01})
		recs[id] = float64((i * 7) % 5)
	}
	var want []string
	for r := 4; r >= 0; r-- {
		for _, x := range c {
			if recs[x.ID] == float64(r) {
				want = append(want, x.ID)
			}
		}
	}
	return c, tbl(100, recs), want
}

func TestStableSortWeightedNoPool40Plus(t *testing.T) {
	c, tb, want := tieData()
	got := ids(RenormaliseWeighted(c, all, tb, nil))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ties lost the stored order:\n got %v\nwant %v", got, want)
	}
}

func TestStableSortPooled40Plus(t *testing.T) {
	c, tb, want := tieData()
	// One genus per candidate (groups of one), then one genus per record class
	// (several equal members in a group, which the group walk reorders).
	for _, perClass := range []bool{false, true} {
		genus := map[string]string{}
		cy := map[string]float64{}
		for i, x := range c {
			if perClass {
				genus[x.ID] = fmt.Sprintf("G%d", (i*7)%5)
			} else {
				genus[x.ID] = "G" + x.ID
			}
			cy[x.ID] = 10
		}
		pool := &Pool{Genus: genus, StateYear: tb, CountryYear: tbl(1000, cy)}
		got := ids(RenormaliseWeighted(c, all, tb, pool))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("perClass %v: ties lost the stored order:\n got %v\nwant %v", perClass, got, want)
		}
	}
}

// ---- Feed from the top, equality (review item 5a) ----

// README 2.3: `if allowed(c.id) or not (c.p > bestAllowed): continue`. A removed
// candidate feeds only when its p is STRICTLY above the best kept p, so a p equal
// to the best kept p does not feed.
func TestPoolFeedEqualToBestKeptDoesNotFeed(t *testing.T) {
	genus, cy, tb, notTop := feedData()
	c := pcs("top", 0.3, "a", 0.3, "b", 0.1, "o", 0.2) // top (removed, genus G) equals the best kept p, a
	got := RenormaliseWeighted(c, notTop, tb, &Pool{Genus: genus, CountryYear: cy})
	soft := func(f float64) float64 { return f + 0.01*1e-4 + 1e-9 }
	pa := 0.3 * math.Pow(soft(0.01), 0.75)
	pb := 0.1 * math.Pow(soft(0.02), 0.75)
	gg := 0.4 * math.Pow(0.03+1e-6, 0.25) // group G p is a + b = 0.4: top's 0.3 is NOT added
	wa := gg * pa / (pa + pb)
	wb := gg * pb / (pa + pb)
	wo := 0.2 * math.Pow(0.03+1e-6, 0.25)
	tail := 1 - (0.3 + 0.3 + 0.1 + 0.2)
	d := wa + wb + wo + tail*math.Pow(1e-6, 0.25)
	pnear(t, "a", pOf(got, "a"), wa/d, tol12)
	pnear(t, "b", pOf(got, "b"), wb/d, tol12)
	pnear(t, "o", pOf(got, "o"), wo/d, tol12)
	// Just above the best kept p it does feed, so the case sits on the edge.
	c2 := pcs("top", math.Nextafter(0.3, 1), "a", 0.3, "b", 0.1, "o", 0.2)
	fed := RenormaliseWeighted(c2, notTop, tb, &Pool{Genus: genus, CountryYear: cy})
	if math.Abs(pOf(fed, "a")-pOf(got, "a")) < 1e-3 {
		t.Errorf("a strictly higher removed p did not feed: %v vs %v", pOf(fed, "a"), pOf(got, "a"))
	}
}
