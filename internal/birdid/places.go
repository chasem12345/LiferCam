package birdid

// The place pack: the state and month tables of every area LiferList covers,
// in one file that ships with the program, so naming can be narrowed by place
// and month with no network and no sign-in.
//
// The file is gzip over plain text lines, and nothing else needs more than the
// standard library to read it. Every line is one record:
//
//	lifercam-places 1              the format, then its version
//	edition v2026                  the taxonomy edition every id belongs to
//	built 2026-12-25T10:00:00Z     when the pack was made
//	credit {"counts":...}          the credit text, one JSON object
//	answers 1248                   how many A lines follow
//	tables 1500                    how many tables the file holds (T records)
//	species 1620                   how many ids the id list holds
//	A US US-OK 12 7 8 9 10 counts-US-OK-12.json
//	                               an answer: country, state ("-" none), month,
//	                               then the numbers of its stateMonth,
//	                               countryMonth, stateYear and countryYear
//	                               tables ("-" none), then the file it came from
//	ids 1620                       the id list, one id a line, sorted
//	L US 1339                      a country's species list: the next line holds
//	<index> <index> ...            that many indexes into the id list, in the
//	                               order of the answer's list
//	T 7 US-OK 12 2078947 1295      a table: its number, area, month, N and how
//	<index>=<records> ...          many species, then the species with their
//	                               records (the id list's index, then the count)
//	end
//
// The A lines come first, so what is in the pack is known after reading a few
// lines; one place is then found in a single pass that skips the lines it does
// not need and stops after the last one it does. A table, a country list and a
// state's year table that many answers share is stored once. A table whose N is
// not above 0 does not exist (it is "-"), the rule NewPlace applies anyway.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PlacesFormat is the version of the pack file this program writes and reads.
const PlacesFormat = 1

const placesMagic = "lifercam-places"

// ErrNotInPack is wrapped by every error that says a country, a state or a
// month is not in the place pack, so a caller can tell it from a damaged file.
var ErrNotInPack = errors.New("not in the place pack")

// PlaceCredit is the credit text that must be shown wherever these counts are
// used. Its fields are LiferList's own (PlaceDataCredit in
// packages/shared/src/region-counts.ts).
type PlaceCredit struct {
	Counts        string `json:"counts"`
	List          string `json:"list"`
	LicenseURL    string `json:"licenseUrl"`
	NotAffiliated string `json:"notAffiliated"`
}

// Text is the whole credit as paragraphs, for a screen or a licence file.
func (c PlaceCredit) Text() string {
	parts := []string{c.Counts, c.List}
	if c.LicenseURL != "" {
		parts = append(parts, "Licence: "+c.LicenseURL)
	}
	parts = append(parts, c.NotAffiliated)
	var out []string
	for _, s := range parts {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n\n")
}

// complete reports whether both credit paragraphs are there.
func (c PlaceCredit) complete() bool {
	return strings.TrimSpace(c.Counts) != "" && strings.TrimSpace(c.List) != ""
}

// PlaceDataCredit is the credit as LiferList words it, copied from
// packages/shared/src/region-counts.ts (PLACE_DATA_CREDIT, lines 28 to 46 at
// the time of writing). The packer uses the credit the saved answers carry;
// this is what it falls back to when they carry none.
var PlaceDataCredit = PlaceCredit{
	Counts: "In the United States, Canada, Mexico and the United Kingdom, suggestions on a paid plan also lean toward the birds recorded most " +
		"often in the state or province and at that time of year. Those counts come from one dataset: Imani J, Audette C, Auer T, Barker S, Barry J, " +
		"Charnoky M, Crowley C, Curtis J, Davies I, Davis C, Diaz R, Feinberg S, Fink D, Ganger J, Garrett J, Hanks C, Hayes M, " +
		"Hochachka W, Iliff M, Jordan A, Ligocki S, Long T, Morris W, Morrow S, Oldham L, Padilla Obregon F, Robinson O, Rodewald A, " +
		"Schloss M, Sims B, Smith A, Smith J, Smith M, Stillman A, Stokowski M, Strimas-Mackey M, Sullivan B, Tedeschi A, Weber D, " +
		"Wolf H, Wood C (2026). EOD – eBird Observation Dataset. Cornell Lab of Ornithology. Sampling event dataset " +
		"https://doi.org/10.15468/aomfnb accessed via GBIF.org on 2026-11-27 (CC BY 4.0). We hold only how many records each species " +
		"has per state or province and month; no observation, observer or place is stored, and nothing about your photos is sent to " +
		"GBIF or to the Cornell Lab.",
	List: "The list of birds known from each country, which limits the suggestions, is built from GBIF-mediated occurrence data " +
		"(CC0 and CC BY datasets only), including the eBird Observation Dataset (Cornell Lab of Ornithology, CC BY 4.0, " +
		"doi.org/10.15468/aomfnb), accessed via GBIF.org on 27 November 2026. The lists hold species names and record counts only; " +
		"no observation, observer or place is stored.",
	LicenseURL:    "https://creativecommons.org/licenses/by/4.0/",
	NotAffiliated: "LiferList isn't affiliated with eBird, the Cornell Lab of Ornithology or AviList.",
}

// PlaceArea is one area of the pack and the months it has an answer for.
type PlaceArea struct {
	Country string
	State   string // "" for the country alone
	Months  []int  // ascending
}

// Name is the area as messages spell it: the state, else the country.
func (a PlaceArea) Name() string {
	if a.State != "" {
		return a.State
	}
	return a.Country
}

type placeKey struct {
	country, state string
	month          int
}

// placeRef is what an A line says: the table numbers (-1: none) in the order
// stateMonth, countryMonth, stateYear, countryYear, and the file it came from.
type placeRef struct {
	tables [4]int
	file   string
}

// Places is an open place pack. It keeps only the list of what is inside; each
// place is read from the file when asked for and nothing of it is kept.
type Places struct {
	path    string
	edition string
	built   time.Time
	credit  PlaceCredit
	answers int
	tables  int
	species int
	refs    map[placeKey]placeRef
	areas   []PlaceArea
}

// lines reads a pack file line by line and counts them for error texts.
type packLines struct {
	path string
	f    *os.File
	gz   *gzip.Reader
	sc   *bufio.Scanner
	n    int
}

func openPackLines(path string) (*packLines, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("birdid: the place pack %s cannot be read: %w", path, err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("birdid: %s is not a place pack", path)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	return &packLines{path: path, f: f, gz: gz, sc: sc}, nil
}

func (r *packLines) close() { r.f.Close() }

// next is the next line, without its end. The bytes are good until the next call.
func (r *packLines) next() ([]byte, bool) {
	if !r.sc.Scan() {
		return nil, false
	}
	r.n++
	return r.sc.Bytes(), true
}

// damaged is the error for a line that is missing or wrong.
func (r *packLines) damaged() error {
	if r.sc.Err() != nil {
		return fmt.Errorf("birdid: the place pack %s is damaged (it stops unpacking after line %d)", r.path, r.n)
	}
	return fmt.Errorf("birdid: the place pack %s is damaged (line %d)", r.path, r.n+1)
}

func (r *packLines) damagedHere() error {
	return fmt.Errorf("birdid: the place pack %s is damaged (line %d)", r.path, r.n)
}

// keyed reads a line "<key> <rest>" and returns rest.
func (r *packLines) keyed(key string) (string, error) {
	line, ok := r.next()
	if !ok {
		return "", r.damaged()
	}
	rest, found := strings.CutPrefix(string(line), key+" ")
	if !found {
		return "", r.damagedHere()
	}
	return rest, nil
}

func (r *packLines) keyedInt(key string) (int, error) {
	rest, err := r.keyed(key)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return 0, r.damagedHere()
	}
	return n, nil
}

// OpenPlaces opens a place pack and reads its header and its list of answers.
// The tables stay in the file.
func OpenPlaces(path string) (*Places, error) {
	r, err := openPackLines(path)
	if err != nil {
		return nil, err
	}
	defer r.close()
	line, ok := r.next()
	if !ok {
		return nil, fmt.Errorf("birdid: %s is not a place pack", path)
	}
	magic, ver, _ := strings.Cut(string(line), " ")
	if magic != placesMagic {
		return nil, fmt.Errorf("birdid: %s is not a place pack", path)
	}
	if v, err := strconv.Atoi(ver); err != nil || v != PlacesFormat {
		return nil, fmt.Errorf("birdid: the place pack %s is format %q but this program reads format %d", path, shortText(ver), PlacesFormat)
	}
	p := &Places{path: path, refs: map[placeKey]placeRef{}}
	if p.edition, err = r.keyed("edition"); err != nil {
		return nil, err
	}
	if p.edition == "" {
		return nil, r.damagedHere()
	}
	built, err := r.keyed("built")
	if err != nil {
		return nil, err
	}
	if p.built, err = time.Parse(time.RFC3339, built); err != nil {
		return nil, r.damagedHere()
	}
	cr, err := r.keyed("credit")
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(cr), &p.credit) != nil || !p.credit.complete() {
		return nil, r.damagedHere()
	}
	if p.answers, err = r.keyedInt("answers"); err != nil {
		return nil, err
	}
	if p.tables, err = r.keyedInt("tables"); err != nil {
		return nil, err
	}
	if p.species, err = r.keyedInt("species"); err != nil {
		return nil, err
	}
	for i := 0; i < p.answers; i++ {
		line, ok := r.next()
		if !ok {
			return nil, r.damaged()
		}
		f := strings.SplitN(string(line), " ", 9)
		if len(f) != 9 || f[0] != "A" {
			return nil, r.damagedHere()
		}
		month, merr := strconv.Atoi(f[3])
		if merr != nil || month < 1 || month > 12 || f[1] == "" || f[2] == "" || f[8] == "" {
			return nil, r.damagedHere()
		}
		k := placeKey{country: f[1], month: month}
		if f[2] != "-" {
			k.state = f[2]
		}
		ref := placeRef{file: f[8]}
		for j := 0; j < 4; j++ {
			if f[4+j] == "-" {
				ref.tables[j] = -1
				continue
			}
			n, nerr := strconv.Atoi(f[4+j])
			if nerr != nil || n < 0 || n >= p.tables {
				return nil, r.damagedHere()
			}
			ref.tables[j] = n
		}
		if _, dup := p.refs[k]; dup {
			return nil, r.damagedHere()
		}
		p.refs[k] = ref
	}
	if n, err := r.keyedInt("ids"); err != nil || n != p.species {
		if err != nil {
			return nil, err
		}
		return nil, r.damagedHere()
	}
	p.areas = areasOf(p.refs)
	return p, nil
}

// areasOf groups the answers into areas: by country, the country itself first,
// then its states in code order.
func areasOf(refs map[placeKey]placeRef) []PlaceArea {
	type ak struct{ country, state string }
	months := map[ak][]int{}
	for k := range refs {
		a := ak{k.country, k.state}
		months[a] = append(months[a], k.month)
	}
	out := make([]PlaceArea, 0, len(months))
	for a, m := range months {
		sort.Ints(m)
		out = append(out, PlaceArea{Country: a.country, State: a.state, Months: m})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Country != out[j].Country {
			return out[i].Country < out[j].Country
		}
		return out[i].State < out[j].State
	})
	return out
}

// shortText cuts a text that came from outside to something fit for a message.
func shortText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 20 {
			b.WriteString("...")
			break
		}
		if r < ' ' || r == 0x7f {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Path is the file the pack was opened from.
func (p *Places) Path() string { return p.path }

// Edition is the taxonomy edition of every id in the pack.
func (p *Places) Edition() string { return p.edition }

// Built is when the pack was made.
func (p *Places) Built() time.Time { return p.built }

// Credit is the credit text to show wherever the pack's counts are used.
func (p *Places) Credit() PlaceCredit { return p.credit }

// Areas lists what is in the pack: every country and state with the months it
// has, for a settings screen. The slice is a copy.
func (p *Places) Areas() []PlaceArea {
	out := make([]PlaceArea, len(p.areas))
	for i, a := range p.areas {
		out[i] = PlaceArea{Country: a.Country, State: a.State, Months: append([]int(nil), a.Months...)}
	}
	return out
}

// Answers is how many (area, month) answers the pack holds; Tables how many
// distinct tables; Species how many distinct ids.
func (p *Places) Answers() (answers, tables, species int) { return p.answers, p.tables, p.species }

// Source is the name of the saved answer file the place came from, "" when the
// pack has no such place.
func (p *Places) Source(country, state string, month int) string {
	return p.refs[placeKey{country, state, month}].file
}

// check says why a place is not in the pack, nil when it is.
func (p *Places) check(country, state string, month int) error {
	if month < 1 || month > 12 {
		return errors.New("birdid: a month must be 1 to 12")
	}
	haveCountry, haveState := false, false
	for _, a := range p.areas {
		if a.Country != country {
			continue
		}
		haveCountry = true
		if a.State == state {
			haveState = true
		}
	}
	switch {
	case !haveCountry:
		return fmt.Errorf("birdid: the country %q is %w", shortText(country), ErrNotInPack)
	case !haveState && state != "":
		return fmt.Errorf("birdid: the state %q is %w", shortText(state), ErrNotInPack)
	case !haveState:
		return fmt.Errorf("birdid: the country %s alone is %w (only its states are)", country, ErrNotInPack)
	}
	if _, ok := p.refs[placeKey{country, state, month}]; !ok {
		return fmt.Errorf("birdid: month %d of %s is %w", month, firstNonEmpty(state, country), ErrNotInPack)
	}
	return nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Counts is the saved answer for a place and month, read from the pack: equal
// to what ReadCounts gives for the answer it was made from (a table that did
// not exist there stays nil). state "" is the country alone. Nothing of the
// pack stays in memory afterwards. Whether the edition fits the species labels
// is NewPlace's check, not this one's.
func (p *Places) Counts(country, state string, month int) (*Counts, error) {
	if err := p.check(country, state, month); err != nil {
		return nil, err
	}
	ref := p.refs[placeKey{country, state, month}]
	r, err := openPackLines(p.path)
	if err != nil {
		return nil, err
	}
	defer r.close()
	// Skip the header and the A lines.
	for {
		line, ok := r.next()
		if !ok {
			return nil, r.damaged()
		}
		if bytes.HasPrefix(line, []byte("ids ")) {
			break
		}
	}
	ids := make([]string, p.species)
	for i := range ids {
		line, ok := r.next()
		if !ok {
			return nil, r.damaged()
		}
		ids[i] = string(line)
	}
	c := &Counts{Edition: p.edition, Country: country, Month: month}
	if state != "" {
		s := state
		c.State = &s
	}
	slots := [4]**CountsTable{&c.Tables.StateMonth, &c.Tables.CountryMonth, &c.Tables.StateYear, &c.Tables.CountryYear}
	want := map[int][]int{} // table number -> the slots that take it
	for j, n := range ref.tables {
		if n >= 0 {
			want[n] = append(want[n], j)
		}
	}
	gotList := false
	for !(gotList && len(want) == 0) {
		head, ok := r.next()
		if !ok {
			return nil, r.damaged()
		}
		f := strings.Fields(string(head))
		switch {
		case len(f) == 3 && f[0] == "L":
			data, ok := r.next()
			if !ok {
				return nil, r.damaged()
			}
			if f[1] != country {
				continue
			}
			n, err := strconv.Atoi(f[2])
			if err != nil {
				return nil, r.damagedHere()
			}
			if c.List, err = decodeIndexes(data, ids, n); err != nil {
				return nil, r.damagedHere()
			}
			gotList = true
		case len(f) == 6 && f[0] == "T":
			data, ok := r.next()
			if !ok {
				return nil, r.damaged()
			}
			num, err := strconv.Atoi(f[1])
			if err != nil {
				return nil, r.damagedHere()
			}
			slotNos, wanted := want[num]
			if !wanted {
				continue
			}
			t, err := decodeTable(f, data, ids)
			if err != nil {
				return nil, r.damagedHere()
			}
			for _, j := range slotNos {
				cp := *t
				*slots[j] = &cp
			}
			delete(want, num)
		default:
			return nil, r.damagedHere() // including "end" before everything was found
		}
	}
	return c, nil
}

// decodeIndexes turns "<index> <index> ..." into ids; there must be n.
func decodeIndexes(data []byte, ids []string, n int) ([]string, error) {
	out := make([]string, 0, n)
	for _, tok := range bytes.Fields(data) {
		i, err := strconv.Atoi(string(tok))
		if err != nil || i < 0 || i >= len(ids) {
			return nil, errors.New("bad index")
		}
		out = append(out, ids[i])
	}
	if len(out) != n {
		return nil, errors.New("wrong count")
	}
	return out, nil
}

// decodeTable reads a T record: head fields "T num area month n count" and the
// data line.
func decodeTable(f []string, data []byte, ids []string) (*CountsTable, error) {
	month, err1 := strconv.Atoi(f[3])
	n, err2 := strconv.ParseFloat(f[4], 64)
	count, err3 := strconv.Atoi(f[5])
	if err1 != nil || err2 != nil || err3 != nil || count < 0 {
		return nil, errors.New("bad table head")
	}
	t := &CountsTable{Area: f[2], Month: month, N: n, Records: make(map[string]float64, count)}
	if f[2] == "-" {
		t.Area = ""
	}
	for _, tok := range bytes.Fields(data) {
		a, b, ok := bytes.Cut(tok, []byte("="))
		if !ok {
			return nil, errors.New("bad record")
		}
		i, err := strconv.Atoi(string(a))
		v, err2 := strconv.ParseFloat(string(b), 64)
		if err != nil || err2 != nil || i < 0 || i >= len(ids) {
			return nil, errors.New("bad record")
		}
		t.Records[ids[i]] = v
	}
	if len(t.Records) != count {
		return nil, errors.New("wrong count")
	}
	return t, nil
}

// PlacesStats is what a full read of the pack found.
type PlacesStats struct {
	Countries int // country lists
	Tables    int // distinct tables
	Rows      int // species rows over all tables
}

// Verify reads the whole file and checks it against its own header: every
// answer's tables and list are there, every index is inside the id list and the
// counts agree. A pack that passes loads every place it lists.
func (p *Places) Verify() (PlacesStats, error) {
	var st PlacesStats
	r, err := openPackLines(p.path)
	if err != nil {
		return st, err
	}
	defer r.close()
	for {
		line, ok := r.next()
		if !ok {
			return st, r.damaged()
		}
		if bytes.HasPrefix(line, []byte("ids ")) {
			break
		}
	}
	ids := make([]string, p.species)
	for i := range ids {
		line, ok := r.next()
		if !ok {
			return st, r.damaged()
		}
		ids[i] = string(line)
	}
	lists := map[string]bool{}
	tables := map[int]bool{}
	for {
		head, ok := r.next()
		if !ok {
			return st, r.damaged()
		}
		f := strings.Fields(string(head))
		if len(f) == 1 && f[0] == "end" {
			break
		}
		data, ok := r.next()
		if !ok {
			return st, r.damaged()
		}
		switch {
		case len(f) == 3 && f[0] == "L":
			n, err := strconv.Atoi(f[2])
			if err != nil || lists[f[1]] {
				return st, r.damagedHere()
			}
			if _, err := decodeIndexes(data, ids, n); err != nil {
				return st, r.damagedHere()
			}
			lists[f[1]] = true
			st.Countries++
		case len(f) == 6 && f[0] == "T":
			num, err := strconv.Atoi(f[1])
			if err != nil || tables[num] {
				return st, r.damagedHere()
			}
			t, err := decodeTable(f, data, ids)
			if err != nil {
				return st, r.damagedHere()
			}
			tables[num] = true
			st.Tables++
			st.Rows += len(t.Records)
		default:
			return st, r.damagedHere()
		}
	}
	for k, ref := range p.refs {
		if !lists[k.country] {
			return st, fmt.Errorf("birdid: the place pack %s is damaged (no species list for %s)", p.path, k.country)
		}
		for _, n := range ref.tables {
			if n >= 0 && !tables[n] {
				return st, fmt.Errorf("birdid: the place pack %s is damaged (a table of %s is missing)", p.path, firstNonEmpty(k.state, k.country))
			}
		}
	}
	if st.Tables != p.tables {
		return st, fmt.Errorf("birdid: the place pack %s is damaged (it holds %d tables, not %d)", p.path, st.Tables, p.tables)
	}
	return st, nil
}
