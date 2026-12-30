package birdid

// Making a place pack from a folder of saved region-counts answers.

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PackSummary is what BuildPlaces did.
type PackSummary struct {
	Files     int    // answer files read
	Answers   int    // (area, month) answers packed: one a file
	Countries int    // country lists packed
	Tables    int    // distinct tables packed
	Species   int    // distinct ids
	Edition   string // the edition of every id
	// CreditFrom says where the credit text came from: "the answers" or "built in".
	CreditFrom string
}

// packFile is what is kept about one answer file between the two passes.
type packFile struct {
	name    string // the base name
	country string
	state   string
	month   int
}

// readCreditOf reads the credit object of an answer file, nil when it has none
// (or not both paragraphs). It unwraps LiferCull's cache wrapper the way
// ReadCounts does.
func readCreditOf(path string) *PlaceCredit {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var wrap struct {
		Body json.RawMessage `json:"body"`
	}
	if json.Unmarshal(raw, &wrap) == nil && bytes.HasPrefix(bytes.TrimSpace(wrap.Body), []byte("{")) {
		raw = wrap.Body
	}
	var doc struct {
		Credit *PlaceCredit `json:"credit"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Credit == nil || !doc.Credit.complete() {
		return nil
	}
	return doc.Credit
}

// goodID reports whether an id can be one line of the pack.
func goodID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

func goodWord(s string) bool { return goodID(s) && s != "-" }

// encodeTable is a table as the pack stores it after its number: the head
// fields and the data line, ordered by id index. ok is false for a table that
// does not exist (N not above 0).
func encodeTable(t *CountsTable, index map[string]int) (head, data string, ok bool) {
	if t.table() == nil {
		return "", "", false
	}
	area := t.Area
	if area == "" {
		area = "-"
	}
	keys := make([]int, 0, len(t.Records))
	vals := make(map[int]float64, len(t.Records))
	for id, v := range t.Records {
		i := index[id]
		keys = append(keys, i)
		vals[i] = v
	}
	sort.Ints(keys)
	var b strings.Builder
	for n, i := range keys {
		if n > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('=')
		b.WriteString(strconv.FormatFloat(vals[i], 'f', -1, 64))
	}
	head = fmt.Sprintf("%s %d %s %d", area, t.Month, strconv.FormatFloat(t.N, 'f', -1, 64), len(keys))
	return head, b.String(), true
}

// BuildPlaces reads every answer file "counts-*.json" in dir (both shapes
// ReadCounts accepts) and writes the place pack to w. It fails, naming the
// files, when two answers disagree where they must: another edition, the same
// place twice, a country's list or a table that should be the same in two files
// (a country's year table, a country's table of one month, a state's year
// table) and is not. built is the time written into the pack.
func BuildPlaces(dir string, w io.Writer, built time.Time) (*PackSummary, error) {
	names, err := filepath.Glob(filepath.Join(dir, "counts-*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var files []packFile
	for _, n := range names {
		if st, err := os.Stat(n); err == nil && st.Mode().IsRegular() {
			files = append(files, packFile{name: filepath.Base(n)})
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("birdid: the folder %s has no counts-*.json files", dir)
	}
	sum := &PackSummary{Files: len(files)}

	// Pass 1: what must hold for every file, and the ids.
	idSet := map[string]bool{}
	seen := map[placeKey]string{}
	var credit *PlaceCredit
	creditFile := ""
	for i := range files {
		f := &files[i]
		path := filepath.Join(dir, f.name)
		c, err := ReadCounts(path)
		if err != nil {
			return nil, err
		}
		if sum.Edition == "" {
			sum.Edition = c.Edition
			if !goodWord(c.Edition) {
				return nil, fmt.Errorf("birdid: %s has an edition that cannot be packed", f.name)
			}
		} else if c.Edition != sum.Edition {
			return nil, fmt.Errorf("birdid: the files %s and %s are for different editions", files[0].name, f.name)
		}
		f.country, f.month = c.Country, c.Month
		if c.State != nil {
			f.state = *c.State
		}
		if !goodWord(f.country) || (f.state != "" && !goodWord(f.state)) {
			return nil, fmt.Errorf("birdid: %s has a country or state that cannot be packed", f.name)
		}
		if f.month < 1 || f.month > 12 {
			return nil, fmt.Errorf("birdid: %s is for month %d; a pack holds months 1 to 12", f.name, f.month)
		}
		if !c.Usable() {
			return nil, fmt.Errorf("birdid: %s lists only %d species: too few to use", f.name, len(c.List))
		}
		k := placeKey{f.country, f.state, f.month}
		if other, dup := seen[k]; dup {
			return nil, fmt.Errorf("birdid: the files %s and %s are for the same place and month", other, f.name)
		}
		seen[k] = f.name
		for _, id := range c.List {
			if !goodID(id) {
				return nil, fmt.Errorf("birdid: %s has a species id that cannot be packed", f.name)
			}
			idSet[id] = true
		}
		for _, t := range []*CountsTable{c.Tables.StateMonth, c.Tables.CountryMonth, c.Tables.StateYear, c.Tables.CountryYear} {
			if t.table() == nil {
				continue
			}
			for id := range t.Records {
				if !goodID(id) {
					return nil, fmt.Errorf("birdid: %s has a species id that cannot be packed", f.name)
				}
				idSet[id] = true
			}
		}
		if cr := readCreditOf(path); cr != nil {
			if credit == nil {
				credit, creditFile = cr, f.name
			} else if *cr != *credit {
				return nil, fmt.Errorf("birdid: the credit text of %s and %s differs", creditFile, f.name)
			}
		}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	index := make(map[string]int, len(ids))
	for i, id := range ids {
		index[id] = i
	}
	sum.Species = len(ids)
	if credit == nil {
		credit, sum.CreditFrom = &PlaceDataCredit, "built in"
	} else {
		sum.CreditFrom = "the answers"
	}

	// Pass 2: the lists and tables, each stored once.
	type owner struct {
		line string // the content that must match
		file string
	}
	lists := map[string]owner{}  // country -> the list line
	shared := map[string]owner{} // "cy US", "cm US 5", "sy US-OK" -> the table's content
	tableNo := map[string]int{}  // table content -> its number
	var tableText []string       // by number: "head\ndata"
	type answerLine struct {
		country, state string
		month          int
		tables         [4]int
		file           string
	}
	var answers []answerLine
	for _, f := range files {
		c, err := ReadCounts(filepath.Join(dir, f.name))
		if err != nil {
			return nil, err
		}
		var lb strings.Builder
		for i, id := range c.List {
			if i > 0 {
				lb.WriteByte(' ')
			}
			lb.WriteString(strconv.Itoa(index[id]))
		}
		line := fmt.Sprintf("%d\n%s", len(c.List), lb.String())
		if o, ok := lists[f.country]; !ok {
			lists[f.country] = owner{line, f.name}
		} else if o.line != line {
			return nil, fmt.Errorf("birdid: the species list of %s differs between the files %s and %s", f.country, o.file, f.name)
		}
		a := answerLine{country: f.country, state: f.state, month: f.month, file: f.name}
		roles := []struct {
			t      *CountsTable
			slot   string // what must be the same in other files; "" = nothing
			what   string
			isStat bool
		}{
			{c.Tables.StateMonth, "", "", true},
			{c.Tables.CountryMonth, fmt.Sprintf("cm %s %d", f.country, f.month), "the " + f.country + " table of month " + strconv.Itoa(f.month), false},
			{c.Tables.StateYear, "sy " + f.state, "the all-year table of " + f.state, true},
			{c.Tables.CountryYear, "cy " + f.country, "the all-year table of " + f.country, false},
		}
		for j, ro := range roles {
			a.tables[j] = -1
			if ro.isStat && f.state == "" {
				continue // a country answer has no state tables
			}
			content := ""
			if head, data, ok := encodeTable(ro.t, index); ok {
				content = head + "\n" + data
				n, known := tableNo[content]
				if !known {
					n = len(tableText)
					tableNo[content] = n
					tableText = append(tableText, content)
				}
				a.tables[j] = n
			}
			if ro.slot != "" {
				if o, ok := shared[ro.slot]; !ok {
					shared[ro.slot] = owner{content, f.name}
				} else if o.line != content {
					return nil, fmt.Errorf("birdid: %s differs between the files %s and %s", ro.what, o.file, f.name)
				}
			}
		}
		answers = append(answers, a)
	}
	sort.Slice(answers, func(i, j int) bool {
		x, y := answers[i], answers[j]
		if x.country != y.country {
			return x.country < y.country
		}
		if x.state != y.state {
			return x.state < y.state
		}
		return x.month < y.month
	})
	sum.Answers, sum.Tables, sum.Countries = len(answers), len(tableText), len(lists)

	// Write.
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	bw := &lineWriter{w: gz}
	credJSON, err := json.Marshal(credit)
	if err != nil {
		return nil, err
	}
	bw.printf("%s %d\n", placesMagic, PlacesFormat)
	bw.printf("edition %s\n", sum.Edition)
	bw.printf("built %s\n", built.UTC().Format(time.RFC3339))
	bw.printf("credit %s\n", credJSON)
	bw.printf("answers %d\ntables %d\nspecies %d\n", len(answers), len(tableText), len(ids))
	for _, a := range answers {
		state := a.state
		if state == "" {
			state = "-"
		}
		var refs [4]string
		for j, n := range a.tables {
			refs[j] = "-"
			if n >= 0 {
				refs[j] = strconv.Itoa(n)
			}
		}
		bw.printf("A %s %s %d %s %s %s %s %s\n", a.country, state, a.month, refs[0], refs[1], refs[2], refs[3], a.file)
	}
	bw.printf("ids %d\n", len(ids))
	for _, id := range ids {
		bw.printf("%s\n", id)
	}
	countries := make([]string, 0, len(lists))
	for c := range lists {
		countries = append(countries, c)
	}
	sort.Strings(countries)
	for _, c := range countries {
		head, data, _ := strings.Cut(lists[c].line, "\n")
		bw.printf("L %s %s\n%s\n", c, head, data)
	}
	for n, text := range tableText {
		head, data, _ := strings.Cut(text, "\n")
		bw.printf("T %d %s\n%s\n", n, head, data)
	}
	bw.printf("end\n")
	if bw.err != nil {
		return nil, bw.err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return sum, nil
}

// lineWriter keeps the first write error.
type lineWriter struct {
	w   io.Writer
	err error
}

func (l *lineWriter) printf(format string, a ...any) {
	if l.err == nil {
		_, l.err = fmt.Fprintf(l.w, format, a...)
	}
}

// WritePlacesFile makes the pack from the answers in dir and writes it to out,
// by way of a part-written file that is read back and checked first. It
// returns what went in and what a full read of the new file found.
func WritePlacesFile(dir, out string, built time.Time) (*PackSummary, PlacesStats, error) {
	tmp := out + ".new"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, PlacesStats{}, fmt.Errorf("birdid: could not write %s: %w", tmp, err)
	}
	sum, err := BuildPlaces(dir, f, built)
	if cerr := f.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("birdid: could not write %s: %w", tmp, cerr)
	}
	var st PlacesStats
	if err == nil {
		var p *Places
		if p, err = OpenPlaces(tmp); err == nil {
			st, err = p.Verify()
		}
	}
	if err != nil {
		_ = os.Remove(tmp)
		return nil, st, err
	}
	if err := os.Rename(tmp, out); err != nil {
		_ = os.Remove(tmp)
		return nil, st, fmt.Errorf("birdid: could not write %s: %w", out, err)
	}
	return sum, st, nil
}
