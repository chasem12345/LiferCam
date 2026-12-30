package birdid

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// packDoc is a region-counts answer made from its place alone, so two answers
// that must share a table do share it. The list is 60 ids (the country's own
// order); a state "US-AK" has no state tables at all and "US-TX" has a state
// month table that is empty.
func packDoc(country, state string, month int) map[string]any {
	var list []string
	for i := 0; i < 60; i++ {
		list = append(list, fmt.Sprintf("sp%02d", i))
	}
	if country == "CA" { // another order and a species of its own
		list[0], list[59] = list[59], list[0]
		list = append(list, "sp99")
	}
	tbl := func(area string, m int, n float64, seed int) map[string]any {
		rec := map[string]float64{}
		for i := 0; i < 12; i++ {
			rec[fmt.Sprintf("sp%02d", (i*7+seed)%60)] = float64(1 + (i*seed)%97)
		}
		rec["sp59"] = 0.5 // not a whole number
		return map[string]any{"area": area, "month": m, "n": n, "records": rec}
	}
	cseed := int(country[0])
	sseed := 0
	for _, r := range state {
		sseed += int(r)
	}
	doc := map[string]any{"edition": "v2026", "country": country, "month": month, "list": list}
	if state == "" {
		doc["state"] = nil
	} else {
		doc["state"] = state
	}
	tables := map[string]any{
		"countryMonth": tbl(country, month, 5000+float64(month), cseed+month),
		"countryYear":  tbl(country, 0, 60000, cseed),
		"stateMonth":   nil,
		"stateYear":    nil,
	}
	if state != "" {
		tables["stateMonth"] = tbl(state, month, 1000+float64(month), sseed+month)
		tables["stateYear"] = tbl(state, 0, 12000, sseed)
	}
	switch state {
	case "US-TX":
		tables["stateMonth"] = map[string]any{"area": state, "month": month, "n": 0, "records": map[string]float64{}}
	case "US-AK":
		tables["stateMonth"], tables["stateYear"] = nil, nil
	}
	doc["tables"] = tables
	return doc
}

func putAnswer(t *testing.T, dir string, doc any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	m := doc
	var name string
	if d, ok := m.(map[string]any); ok {
		name = fmt.Sprintf("counts-%v-%v.json", d["country"], d["month"])
		if s, ok := d["state"].(string); ok {
			name = fmt.Sprintf("counts-%v-%v.json", s, d["month"])
		}
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

type packCase struct {
	country, state string
	month          int
}

var packCases = []packCase{
	{"US", "", 11}, {"US", "US-OK", 12}, {"US", "US-OK", 1}, {"US", "US-TX", 12},
	{"US", "US-AK", 12}, {"CA", "CA-ON", 5}, {"CA", "", 5},
}

func buildPack(t *testing.T, dir string) (string, *PackSummary) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "places.pack")
	sum, _, err := WritePlacesFile(dir, out, time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return out, sum
}

// sameCounts checks the packed answer against the original the way the program
// uses it: every field equal, and a table that did not exist (nil, or N not
// above 0) is nil in the pack.
func sameCounts(t *testing.T, label string, got, want *Counts) {
	t.Helper()
	if got.Edition != want.Edition || got.Country != want.Country || got.Month != want.Month || !reflect.DeepEqual(got.State, want.State) {
		t.Errorf("%s: header %+v differs from %+v", label, got, want)
	}
	if !reflect.DeepEqual(got.List, want.List) {
		t.Errorf("%s: the list differs", label)
	}
	pairs := [][2]*CountsTable{
		{got.Tables.StateMonth, want.Tables.StateMonth}, {got.Tables.CountryMonth, want.Tables.CountryMonth},
		{got.Tables.StateYear, want.Tables.StateYear}, {got.Tables.CountryYear, want.Tables.CountryYear},
	}
	for i, p := range pairs {
		if p[1].table() == nil {
			if p[0] != nil {
				t.Errorf("%s: table %d should not exist", label, i)
			}
			continue
		}
		if !reflect.DeepEqual(p[0], p[1]) {
			t.Errorf("%s: table %d is %+v, want %+v", label, i, p[0], p[1])
		}
	}
	// What naming sees is the same too.
	l := &Labels{Edition: want.Edition, IDs: want.List}
	names := &Names{birds: map[string]Name{"sp00": {Scientific: "Aa bb"}, "sp01": {Scientific: "Aa cc"}}}
	pg, err1 := NewPlace(l, got, nil, names)
	pw, err2 := NewPlace(l, want, nil, names)
	if (err1 == nil) != (err2 == nil) {
		t.Fatalf("%s: NewPlace: %v and %v", label, err1, err2)
	}
	if err1 == nil && (!reflect.DeepEqual(pg.tables, pw.tables) || pg.Describe() != pw.Describe() || pg.Weighted != pw.Weighted) {
		t.Errorf("%s: NewPlace builds another place", label)
	}
}

func TestPackRoundTrip(t *testing.T) {
	dir := t.TempDir()
	for i, c := range packCases {
		p := putAnswer(t, dir, packDoc(c.country, c.state, c.month))
		if i == 3 { // LiferCull's cache wrapper is read too
			raw, _ := os.ReadFile(p)
			wrapped, _ := json.Marshal(map[string]any{"etag": "x", "fetched": "2026-12-01T01:22:02Z", "body": json.RawMessage(raw)})
			if err := os.WriteFile(p, wrapped, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, sum := buildPack(t, dir)
	if sum.Answers != len(packCases) || sum.Countries != 2 || sum.Edition != "v2026" || sum.CreditFrom != "built in" {
		t.Errorf("summary %+v", sum)
	}
	if sum.Tables >= 4*sum.Answers {
		t.Errorf("%d tables for %d answers: nothing was shared", sum.Tables, sum.Answers)
	}
	p, err := OpenPlaces(out)
	if err != nil {
		t.Fatal(err)
	}
	if p.Edition() != "v2026" || !p.Built().Equal(time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)) || p.Credit() != PlaceDataCredit {
		t.Errorf("header: %s %v", p.Edition(), p.Built())
	}
	for _, c := range packCases {
		name := fmt.Sprintf("%s-%d", firstNonEmpty(c.state, c.country), c.month)
		want, err := ReadCounts(filepath.Join(dir, fmt.Sprintf("counts-%s.json", name)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.Counts(c.country, c.state, c.month)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sameCounts(t, name, got, want)
		if p.Source(c.country, c.state, c.month) != fmt.Sprintf("counts-%s.json", name) {
			t.Errorf("%s: source %q", name, p.Source(c.country, c.state, c.month))
		}
	}
	want := []PlaceArea{
		{"CA", "", []int{5}}, {"CA", "CA-ON", []int{5}}, {"US", "", []int{11}},
		{"US", "US-AK", []int{12}}, {"US", "US-OK", []int{1, 12}}, {"US", "US-TX", []int{12}},
	}
	if got := p.Areas(); !reflect.DeepEqual(got, want) {
		t.Errorf("areas %+v", got)
	}
	st, err := p.Verify()
	if err != nil || st.Countries != 2 || st.Tables != sum.Tables {
		t.Errorf("verify %+v %v", st, err)
	}
	// US-TX has an empty state month table, US-AK none: both fall back.
	for _, s := range []string{"US-TX", "US-AK"} {
		c, _ := p.Counts("US", s, 12)
		if c.Tables.StateMonth != nil {
			t.Errorf("%s: a state month table appeared", s)
		}
	}
}

func TestPackCreditFromTheAnswers(t *testing.T) {
	dir := t.TempDir()
	doc := packDoc("US", "US-OK", 12)
	doc["credit"] = map[string]any{"counts": "C text", "list": "L text", "licenseUrl": "https://x.example/l", "notAffiliated": "N text"}
	putAnswer(t, dir, doc)
	doc2 := packDoc("US", "US-OK", 1) // no credit: fine, the others agree
	putAnswer(t, dir, doc2)
	out, sum := buildPack(t, dir)
	if sum.CreditFrom != "the answers" {
		t.Errorf("summary %+v", sum)
	}
	p, err := OpenPlaces(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Credit(); got.Counts != "C text" || got.NotAffiliated != "N text" {
		t.Errorf("credit %+v", got)
	}
	if !strings.Contains(p.Credit().Text(), "L text") || !strings.Contains(p.Credit().Text(), "https://x.example/l") {
		t.Errorf("text %q", p.Credit().Text())
	}
	doc3 := packDoc("US", "US-OK", 2)
	doc3["credit"] = map[string]any{"counts": "other", "list": "L text"}
	putAnswer(t, dir, doc3)
	if _, _, err := WritePlacesFile(dir, filepath.Join(t.TempDir(), "x"), time.Now()); err == nil || !strings.Contains(err.Error(), "credit") {
		t.Errorf("a credit that differs was accepted: %v", err)
	}
}

func TestPlacesErrors(t *testing.T) {
	dir := t.TempDir()
	for _, c := range packCases {
		putAnswer(t, dir, packDoc(c.country, c.state, c.month))
	}
	out, _ := buildPack(t, dir)
	p, err := OpenPlaces(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		country, state string
		month          int
		want           string
		notInPack      bool
	}{
		{"FR", "", 5, "country", true},
		{"US", "US-ZZ", 12, "state", true},
		{"CA", "US-OK", 5, "state", true},
		{"US", "US-OK", 6, "month 6 of US-OK", true},
		{"US", "", 12, "month 12 of US", true},
		{"US", "US-OK", 0, "month must be", false},
		{"US", "US-OK", 13, "month must be", false},
	} {
		_, err := p.Counts(c.country, c.state, c.month)
		if err == nil || !strings.Contains(err.Error(), c.want) || errors.Is(err, ErrNotInPack) != c.notInPack {
			t.Errorf("%+v: %v", c, err)
		}
	}
	// Text from outside is cut short and cleaned.
	_, err = p.Counts("US\nsecretsecretsecretsecretsecretsecret", "", 5)
	if err == nil || strings.Contains(err.Error(), "\n") || strings.Contains(err.Error(), "secretsecretsecretsecretsecretsecret") {
		t.Errorf("message %q", err)
	}

	raw, _ := os.ReadFile(out)
	mk := func(name string, b []byte) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Not a pack, an empty file, a missing file.
	for name, b := range map[string][]byte{"text": []byte("hello"), "empty": nil, "gzipOfText": gz(t, "just some text\n")} {
		if _, err := OpenPlaces(mk(name, b)); err == nil || !strings.Contains(err.Error(), "not a place pack") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := OpenPlaces(filepath.Join(t.TempDir(), "none")); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("missing file: %v", err)
	}
	// Another format version.
	text := unpack(t, raw)
	v2 := strings.Replace(text, placesMagic+" 1\n", placesMagic+" 2\n", 1)
	if _, err := OpenPlaces(mk("v2", gz(t, v2))); err == nil || !strings.Contains(err.Error(), "reads format 1") {
		t.Errorf("version: %v", err)
	}
	// Cut off in the middle of the packed data: it opens (the list of answers is
	// there) but a place cannot be read, and Verify says so.
	short := raw[:len(raw)*2/3]
	if q, err := OpenPlaces(mk("cut", short)); err == nil {
		if _, err := q.Counts("US", "US-TX", 12); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("cut file, Counts: %v", err)
		}
		if _, err := q.Verify(); err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("cut file, Verify: %v", err)
		}
	}
	// Damaged text: a record missing from the data, a bad index, a missing end.
	for name, bad := range map[string]string{
		"no end":    strings.Replace(text, "\nend\n", "\n", 1),
		"bad index": strings.Replace(text, "L CA 61\n", "L CA 61\n9999 ", 1),
		"bad count": strings.Replace(text, "answers 7\n", "answers 8\n", 1),
		"no table":  strings.Replace(text, "tables ", "tables 1", 1),
	} {
		q, err := OpenPlaces(mk(name, gz(t, bad)))
		if err == nil {
			_, e1 := q.Verify()
			_, e2 := q.Counts("CA", "", 5)
			if e1 == nil || e2 == nil && name != "no end" && name != "no table" {
				t.Errorf("%s: damage went unseen (Verify %v, Counts %v)", name, e1, e2)
			}
			err = e1
		}
		if err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A place whose edition is not the labels' is NewPlace's refusal, one place for it.
	c, _ := p.Counts("US", "US-OK", 12)
	l := testLabels(60)
	l.Edition = "v2027"
	if _, err := NewPlace(l, c, nil, nil); err == nil || !strings.Contains(err.Error(), "edition") {
		t.Errorf("edition: %v", err)
	}
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

func unpack(t *testing.T, raw []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := b.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestPackerRefusesDisagreement(t *testing.T) {
	type edit func(d map[string]any)
	cases := []struct {
		name  string
		edit  edit // applied to the second file
		want  []string
		other packCase
	}{
		{"edition", func(d map[string]any) { d["edition"] = "v2027" }, []string{"different editions"}, packCase{"US", "US-TX", 12}},
		{"list", func(d map[string]any) { d["list"] = append(d["list"].([]string), "extra") }, []string{"species list of US", "counts-US-OK-12.json", "counts-US-TX-12.json"}, packCase{"US", "US-TX", 12}},
		{"country year", func(d map[string]any) {
			d["tables"].(map[string]any)["countryYear"].(map[string]any)["n"] = 61
		}, []string{"all-year table of US", "counts-US-OK-12.json", "counts-US-TX-12.json"}, packCase{"US", "US-TX", 12}},
		{"country month", func(d map[string]any) {
			d["tables"].(map[string]any)["countryMonth"] = nil
		}, []string{"table of month 12", "counts-US-OK-12.json", "counts-US-TX-12.json"}, packCase{"US", "US-TX", 12}},
		{"state year", func(d map[string]any) {
			d["tables"].(map[string]any)["stateYear"].(map[string]any)["n"] = 5
		}, []string{"all-year table of US-OK", "counts-US-OK-1.json", "counts-US-OK-12.json"}, packCase{"US", "US-OK", 1}},
		{"month 0", func(d map[string]any) { d["month"] = 0 }, []string{"month 0"}, packCase{"US", "US-TX", 12}},
		{"short list", func(d map[string]any) { d["list"] = []string{"a", "b"} }, []string{"too few"}, packCase{"US", "US-TX", 12}},
		{"id with a space", func(d map[string]any) { d["list"] = append(d["list"].([]string), "a b") }, []string{"cannot be packed"}, packCase{"US", "US-TX", 12}},
	}
	for _, c := range cases {
		dir := t.TempDir()
		putAnswer(t, dir, packDoc("US", "US-OK", 12))
		d := packDoc(c.other.country, c.other.state, c.other.month)
		c.edit(d)
		putAnswer(t, dir, d)
		_, _, err := WritePlacesFile(dir, filepath.Join(t.TempDir(), "x"), time.Now())
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q lacks %q", c.name, err, w)
			}
		}
		if strings.Contains(err.Error(), "sp00") {
			t.Errorf("%s: the error quotes a file's content: %q", c.name, err)
		}
	}
	// The same place twice.
	dir := t.TempDir()
	putAnswer(t, dir, packDoc("US", "US-OK", 12))
	raw, _ := os.ReadFile(filepath.Join(dir, "counts-US-OK-12.json"))
	_ = os.WriteFile(filepath.Join(dir, "counts-US-OK-12-again.json"), raw, 0o644)
	if _, _, err := WritePlacesFile(dir, filepath.Join(t.TempDir(), "x"), time.Now()); err == nil || !strings.Contains(err.Error(), "same place") {
		t.Errorf("duplicate: %v", err)
	}
	if _, _, err := WritePlacesFile(t.TempDir(), filepath.Join(t.TempDir(), "x"), time.Now()); err == nil || !strings.Contains(err.Error(), "no counts-*.json") {
		t.Errorf("empty folder: %v", err)
	}
	// A refused pack leaves nothing behind.
	out := filepath.Join(t.TempDir(), "x")
	_, _, _ = WritePlacesFile(dir, out, time.Now())
	if _, err := os.Stat(out + ".new"); err == nil {
		t.Errorf("a part-written pack was left")
	}
}

func TestCoveredAreas(t *testing.T) {
	var states int
	seen := map[string]bool{}
	for _, c := range CoveredCountries {
		for _, s := range c.States {
			states++
			if !strings.HasPrefix(s.Code, c.Code+"-") || seen[s.Code] {
				t.Errorf("state %s of %s", s.Code, c.Code)
			}
			seen[s.Code] = true
		}
	}
	if len(CoveredCountries) != 4 || states != 100 || len(CoveredPlaces()) != 104 {
		t.Errorf("%d countries, %d states, %d places", len(CoveredCountries), states, len(CoveredPlaces()))
	}
}

// A pack of a good many areas: one place loads well inside a second, and what
// the pack costs per answer gives the size of the full set. Skipped with -short.
func TestPlacesAtScale(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a few hundred files")
	}
	rng := rand.New(rand.NewSource(1))
	const species = 1300
	ids := make([]string, species)
	for i := range ids {
		ids[i] = fmt.Sprintf("avibase-%08X", rng.Uint32())
	}
	rec := func(area string, m int, n float64, rows int) map[string]any {
		r := map[string]float64{}
		for _, i := range rng.Perm(species)[:rows] {
			r[ids[i]] = float64(1 + int(n*0.2*rng.Float64()*rng.Float64()*rng.Float64()))
		}
		return map[string]any{"area": area, "month": m, "n": n, "records": r}
	}
	dir := t.TempDir()
	var cy, cm [13]map[string]any
	cy[0] = rec("US", 0, 3e8, 1250)
	for m := 1; m <= 12; m++ {
		cm[m] = rec("US", m, 3e7, 1100)
	}
	var inBytes int64
	const states = 25
	for s := 0; s < states; s++ {
		state := fmt.Sprintf("US-%02d", s)
		sy := rec(state, 0, 4e6, 900)
		for m := 1; m <= 12; m++ {
			doc := map[string]any{"edition": "v2026", "country": "US", "state": state, "month": m, "list": ids,
				"tables": map[string]any{"stateMonth": rec(state, m, 3e5, 700), "countryMonth": cm[m], "stateYear": sy, "countryYear": cy[0]}}
			raw, _ := json.Marshal(doc)
			inBytes += int64(len(raw))
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("counts-%s-%d.json", state, m)), raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	out := filepath.Join(t.TempDir(), "big.pack")
	start := time.Now()
	sum, st, err := WritePlacesFile(dir, out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(out)
	t.Logf("packed %d answers (%d KB of json) into %d KB in %v; %d tables, %d rows", sum.Answers, inBytes>>10, fi.Size()>>10, time.Since(start).Round(time.Millisecond), st.Tables, st.Rows)
	p, err := OpenPlaces(out)
	if err != nil {
		t.Fatal(err)
	}
	// The last state's last month is read from the far end of the file.
	start = time.Now()
	c, err := p.Counts("US", fmt.Sprintf("US-%02d", states-1), 12)
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one place loaded in %v", took)
	if took > time.Second || len(c.List) != species || c.Tables.StateMonth == nil {
		t.Errorf("took %v, list %d", took, len(c.List))
	}
}

// The three real answers on the bench: pack them, read each place back, and
// compare with ReadCounts of the file. Runs only when LIFERCAM_COUNTS_DIR names
// the folder that holds them.
func TestPlacesRealAnswers(t *testing.T) {
	dir := os.Getenv("LIFERCAM_COUNTS_DIR")
	if dir == "" {
		t.Skip("LIFERCAM_COUNTS_DIR is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "counts-*.json"))
	if len(files) == 0 {
		t.Skip("no counts files there")
	}
	out := filepath.Join(t.TempDir(), "real.pack")
	sum, st, err := WritePlacesFile(dir, out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(out)
	var inBytes int64
	for _, f := range files {
		s, _ := os.Stat(f)
		inBytes += s.Size()
	}
	t.Logf("%d answer files (%d bytes) -> pack of %d bytes; %d tables, %d rows, %d species, credit from %s", sum.Files, inBytes, fi.Size(), st.Tables, st.Rows, sum.Species, sum.CreditFrom)
	p, err := OpenPlaces(out)
	if err != nil {
		t.Fatal(err)
	}
	if p.Credit() != PlaceDataCredit {
		t.Errorf("the credit in the real answers differs from the built-in PlaceDataCredit")
	}
	for _, f := range files {
		want, err := ReadCounts(f)
		if err != nil {
			t.Fatal(err)
		}
		state := ""
		if want.State != nil {
			state = *want.State
		}
		start := time.Now()
		got, err := p.Counts(want.Country, state, want.Month)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s loaded in %v", filepath.Base(f), time.Since(start).Round(time.Millisecond))
		sameCounts(t, filepath.Base(f), got, want)
	}
}
