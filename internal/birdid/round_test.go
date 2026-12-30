package birdid

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"testing"
)

// These tests are LiferCull's tests of JSMathRound, Round4 and StoredTopK
// (internal/liferlist), moved here with the functions. StoredTopK itself lives
// in this test file only: it is the plain reference TopK is held equal to.

// storedTopK makes the stored candidate list from the model's raw
// probabilities, as LiferList's worker does (topK, pipeline.ts): keep the rows
// whose Round4 is above 0, sort by the RAW p descending and, for equal raw p,
// by id ascending in byte order, take the first 50 and store min(1, Round4(p)).
func storedTopK(rows []Candidate) []Candidate {
	kept := make([]Candidate, 0, len(rows))
	for _, r := range rows {
		if Round4(r.P) > 0 {
			kept = append(kept, r)
		}
	}
	sort.SliceStable(kept, func(a, b int) bool {
		if kept[a].P != kept[b].P {
			return kept[a].P > kept[b].P
		}
		return kept[a].ID < kept[b].ID
	})
	if len(kept) > StoredMax {
		kept = kept[:StoredMax]
	}
	out := make([]Candidate, len(kept))
	for i, r := range kept {
		out[i] = Candidate{ID: r.ID, P: math.Min(1, Round4(r.P))}
	}
	return out
}

func cs(args ...any) []Candidate {
	var out []Candidate
	for i := 0; i < len(args); i += 2 {
		out = append(out, Candidate{ID: args[i].(string), P: args[i+1].(float64)})
	}
	return out
}

func sameIDs(t *testing.T, got []Candidate, ids ...string) {
	t.Helper()
	if len(got) != len(ids) {
		t.Fatalf("got %v, want ids %v", got, ids)
	}
	for i := range ids {
		if got[i].ID != ids[i] {
			t.Fatalf("got %v, want ids %v", got, ids)
		}
	}
}

func bitsEqual(a, b []Candidate) bool {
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

func TestRound4Table(t *testing.T) {
	r4 := map[float64]float64{
		0: 0, 1: 1, 0.03125: 0.0313, 0.09375: 0.0938, 0.00004: 0,
		0.66666666: 0.6667, 0.5: 0.5, 0.123449: 0.1234,
		// Round4 is Math.round(p * 1e4) / 1e4, not toFixed(4): a half goes up on the float64 product.
		0.00005: 0.0001, 0.99991: 0.9999,
	}
	for in, want := range r4 {
		if got := Round4(in); got != want {
			t.Errorf("Round4(%v) = %v want %v", in, got, want)
		}
	}
	for _, v := range []float64{0.5, 0.123, 0.001} {
		if Round4(v) != v {
			t.Errorf("not idempotent at %v", v)
		}
	}
}

// JSMathRound is Math.round: halves go toward +infinity, and it is not floor(x+0.5).
func TestJSMathRound(t *testing.T) {
	for in, want := range map[float64]float64{
		0: 0, 0.5: 1, 1.5: 2, 2.5: 3, 0.4999: 0, -0.5: 0, -1.5: -1, -2.5: -2, -2.6: -3,
		0.49999999999999994: 0, // floor(x+0.5) would give 1
		4503599627370497:    4503599627370497,
	} {
		if got := JSMathRound(in); got != want {
			t.Errorf("JSMathRound(%v) = %v want %v", in, got, want)
		}
	}
	if !math.IsNaN(JSMathRound(math.NaN())) || !math.IsInf(JSMathRound(math.Inf(1)), 1) {
		t.Error("NaN or Inf changed")
	}
	// The sign of zero: Math.round(x) is -0 for -0.5 <= x < 0 and for x = -0, +0 for +0.
	for _, x := range []float64{-0.5, -0.4999, -0.2, -1e-300, math.Copysign(0, -1)} {
		if got := JSMathRound(x); got != 0 || !math.Signbit(got) {
			t.Errorf("JSMathRound(%v) = %v (signbit %v) want -0", x, got, math.Signbit(got))
		}
	}
	for _, x := range []float64{0, 0.2, 0.49999999999999994} {
		if got := JSMathRound(x); got != 0 || math.Signbit(got) {
			t.Errorf("JSMathRound(%v) = %v (signbit %v) want +0", x, got, math.Signbit(got))
		}
	}
	// Just below -0.5 it is -1, and the negative halves go up.
	if JSMathRound(-0.5000000000000001) != -1 || JSMathRound(-1.5) != -1 {
		t.Error("negative rounding changed")
	}
}

func TestStoredTopK(t *testing.T) {
	// Raw order, not 4-decimal order: B (0.20004) before A (0.20001), both stored 0.2.
	got := storedTopK(cs("avibase-A", 0.20001, "avibase-B", 0.20004, "avibase-C", 0.5, "avibase-D", 0.00004))
	if !bitsEqual(got, cs("avibase-C", 0.5, "avibase-B", 0.2, "avibase-A", 0.2)) {
		t.Errorf("got %v", got)
	}
	// Equal raw p: id ascending in byte order (capitals before lower case).
	sameIDs(t, storedTopK(cs("b", 0.3, "B", 0.3, "a", 0.3)), "B", "a", "b")
	// p above 1 is stored as 1: min(1, Round4(p)). 1.00005 rounds to 1.0001, so
	// without the min the stored value would be above 1.
	for _, p := range []float64{1.00004, 1.00005, 1.0001, 2, math.Inf(1)} {
		if got = storedTopK(cs("a", p)); len(got) != 1 || got[0].P != 1 {
			t.Errorf("min(1,..) of %v: %v", p, got)
		}
	}
	if Round4(1.00005) != 1.0001 {
		t.Errorf("Round4(1.00005) = %v: the min(1, ..) row no longer discriminates", Round4(1.00005))
	}
	// At most 50 (a literal, not StoredMax), and the input is not changed.
	var rows []Candidate
	for i := 0; i < 60; i++ {
		rows = append(rows, Candidate{ID: fmt.Sprintf("id%03d", i), P: 0.001 + float64(i)/100000})
	}
	first := rows[0]
	got = storedTopK(rows)
	if len(got) != 50 || got[0].ID != "id059" || got[49].ID != "id010" || rows[0] != first {
		t.Errorf("top 50: len %d first %v input[0] %v", len(got), got[0], rows[0])
	}
	if StoredMax != 50 {
		t.Errorf("StoredMax = %d", StoredMax)
	}
	if len(storedTopK(nil)) != 0 {
		t.Error("nil input")
	}
}

// exactRat is the exact value of a float64.
func exactRat(x float64) *big.Rat { return new(big.Rat).SetFloat64(x) }

// refMathRound4 is Math.round(p * 1e4) / 1e4 worked out exactly: the product
// is a float64, Math.round is exact on it (the nearest integer, a half going
// up).
func refMathRound4(p float64) float64 {
	prod := float64(p * 1e4)
	s := exactRat(prod)
	s.Add(s, big.NewRat(1, 2))
	n := new(big.Int).Div(s.Num(), s.Denom()) // floor; the divisor is positive
	nf, _ := new(big.Float).SetInt(n).Float64()
	return nf / 1e4
}

// Round4 against Math.round, at the values where toFixed(4) would differ (the
// product is exactly a half in float64 while the double is below the half).
func TestRound4PinnedAgainstMathRound(t *testing.T) {
	for _, r := range []struct{ in, want float64 }{
		{0.00035, 0.0004}, {0.00045, 0.0005}, {0.00065, 0.0007}, {0.00085, 0.0009}, {0.00095, 0.0010}, {0.00105, 0.0011}, {0.00115, 0.0012},
	} {
		if prod := float64(r.in * 1e4); prod != math.Floor(prod)+0.5 {
			t.Errorf("%v: the product %.17g is not a half; the row does not discriminate", r.in, prod)
		}
		if got := Round4(r.in); got != r.want {
			t.Errorf("Round4(%v) = %v want %v (Math.round)", r.in, got, r.want)
		}
	}
	// A product of exactly 0.49999999999999994: Math.round gives 0; floor(x+0.5) gives 1.
	p := math.Nextafter(0.00005, 0)
	if prod := float64(p * 1e4); prod != 0.49999999999999994 {
		t.Fatalf("the product is %.17g, not 0.49999999999999994", prod)
	}
	if got := Round4(p); got != 0 {
		t.Errorf("Round4(%.20g) = %v want 0", p, got)
	}
	// A negative half: Math.round(-0.5) is -0 (Go's math.Round gives -1).
	if got := Round4(-0.00005); got != 0 || !math.Signbit(got) {
		t.Errorf("Round4(-0.00005) = %v (signbit %v) want -0", got, math.Signbit(got))
	}
	// A sweep against the independent exact reference, halves included.
	for k := 0; k <= 100000; k++ {
		x := float64(k) / 1e5
		if got, want := Round4(x), refMathRound4(x); got != want {
			t.Fatalf("Round4(%v) = %v want %v", x, got, want)
		}
	}
}
