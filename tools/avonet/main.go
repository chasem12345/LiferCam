// Command avonet makes internal/about/traits.tsv: diet, habitat and migration
// for every species of the names file, from AVONET's supplementary dataset 1.
//
//	go run ./tools/avonet -avonet "AVONET Supplementary dataset 1.xlsx" \
//	    -names ~/lifercam/config/bird_names_v2026.json -out internal/about/traits.tsv
//
// The workbook comes from https://doi.org/10.6084/m9.figshare.16586228.v7
// (CC BY 4.0) and is not kept in the repo. It reads the workbook with the
// standard library alone.
//
// A species of the names file is found in AVONET
//  1. by its scientific name, in the eBird, then the BirdLife, then the
//     BirdTree sheet;
//  2. else by its Avibase number, which both the names file and the eBird and
//     BirdLife sheets carry;
//  3. else, for a species moved to another genus, by the second half of its
//     name within the same family ("Astur cooperii" is AVONET's "Accipiter
//     cooperii"), only when one AVONET name of that family ends so and no
//     species found by 1 or 2 has taken it.
package main

import (
	"archive/zip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"lifercam/internal/about"
)

func main() {
	book := flag.String("avonet", "", "AVONET Supplementary dataset 1.xlsx")
	names := flag.String("names", "", "the bird names file")
	out := flag.String("out", "", "the table to write")
	only := flag.String("only", "", "also report how many of the ids in this file, one a line, were found")
	flag.Parse()
	if err := run(*book, *names, *out, *only); err != nil {
		fmt.Fprintln(os.Stderr, "avonet:", err)
		os.Exit(1)
	}
}

type bird struct {
	Scientific  string `json:"scientific"`
	FamilyLatin string `json:"familyLatin"`
}

// row is one species of an AVONET sheet.
type row struct {
	name, family, avibase    string
	niche, level, habitat, m string
}

// The sheets, in the order they are believed, and the number their columns end
// with.
var sheets = []struct{ name, n string }{{"AVONET2_eBird", "2"}, {"AVONET1_BirdLife", "1"}, {"AVONET3_BirdTree", "3"}}

func run(book, namesFile, out, only string) error {
	if book == "" || namesFile == "" || out == "" {
		return errors.New("give -avonet, -names and -out")
	}
	raw, err := os.ReadFile(namesFile)
	if err != nil {
		return err
	}
	var doc struct {
		Birds map[string]bird `json:"birds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("the names file is not valid: %w", err)
	}
	wb, err := openBook(book)
	if err != nil {
		return err
	}
	defer wb.close()
	var all [][]row
	for _, s := range sheets {
		rows, err := wb.species(s.name, s.n)
		if err != nil {
			return err
		}
		all = append(all, rows)
	}

	found, how := match(doc.Birds, all)
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var b strings.Builder
	written := 0
	for _, id := range ids {
		if codes := codes(found[id]); codes != "---" {
			fmt.Fprintf(&b, "%s\t%s\n", id, codes)
			written++
		}
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("%d species in the names file; %d found (%d by name, %d by Avibase number, %d by the second half of the name in the family); %d not found.\n",
		len(doc.Birds), len(found), how[byName], how[byNumber], how[byEpithet], len(doc.Birds)-len(found))
	fmt.Printf("%d written to %s, %d bytes.\n", written, out, b.Len())
	if only != "" {
		return report(only, doc.Birds, found)
	}
	return nil
}

func report(file string, birds map[string]bird, found map[string]row) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	total, have := 0, 0
	var missing []string
	for _, id := range strings.Fields(string(raw)) {
		total++
		if _, ok := found[id]; ok {
			have++
		} else {
			missing = append(missing, birds[id].Scientific)
		}
	}
	slices.Sort(missing)
	fmt.Printf("Of the %d species in %s, %d found. Not found: %s\n", total, path.Base(file), have, strings.Join(missing, ", "))
	return nil
}

const (
	byName = iota
	byNumber
	byEpithet
)

// stem is the second half of a scientific name without its gender ending, which
// changes with the genus ("americana", "americanus").
func stem(name string) string {
	f := strings.Fields(strings.ToLower(name))
	if len(f) != 2 {
		return ""
	}
	for _, end := range []string{"us", "um", "a"} {
		if s, ok := strings.CutSuffix(f[1], end); ok && len(s) > 2 {
			return s
		}
	}
	return f[1]
}

func match(birds map[string]bird, all [][]row) (map[string]row, map[int]int) {
	found, how, taken := map[string]row{}, map[int]int{}, map[string]bool{}
	take := func(id string, r row, by int) {
		found[id] = r
		how[by]++
		taken[strings.ToLower(r.name)] = true
	}
	names := map[string]row{}
	numbers := map[string]row{}
	for _, rows := range all {
		for _, r := range rows {
			if k := strings.ToLower(r.name); k != "" {
				if _, ok := names[k]; !ok {
					names[k] = r
				}
			}
			if k := strings.ToLower(r.avibase); k != "" {
				if _, ok := numbers[k]; !ok {
					numbers[k] = r
				}
			}
		}
	}
	for id, b := range birds {
		if r, ok := names[strings.ToLower(b.Scientific)]; ok {
			take(id, r, byName)
		}
	}
	for id := range birds {
		if _, ok := found[id]; ok {
			continue
		}
		if r, ok := numbers[strings.ToLower(id)]; ok {
			take(id, r, byNumber)
		}
	}
	// family and stem -> the AVONET names that end so.
	ends := map[string]map[string]row{}
	for _, rows := range all {
		for _, r := range rows {
			s := stem(r.name)
			if s == "" || taken[strings.ToLower(r.name)] {
				continue
			}
			k := strings.ToLower(r.family) + " " + s
			if ends[k] == nil {
				ends[k] = map[string]row{}
			}
			if _, ok := ends[k][strings.ToLower(r.name)]; !ok {
				ends[k][strings.ToLower(r.name)] = r
			}
		}
	}
	// And two species of the names file must not share one.
	wanting := map[string][]string{}
	for id, b := range birds {
		if _, ok := found[id]; ok || stem(b.Scientific) == "" {
			continue
		}
		k := strings.ToLower(b.FamilyLatin) + " " + stem(b.Scientific)
		wanting[k] = append(wanting[k], id)
	}
	for k, ids := range wanting {
		if len(ids) == 1 && len(ends[k]) == 1 {
			for _, r := range ends[k] {
				take(ids[0], r, byEpithet)
			}
		}
	}
	return found, how
}

func letter(list []about.Trait, value string) byte {
	for _, t := range list {
		if t.AVONET == strings.TrimSpace(value) {
			return t.Letter
		}
	}
	return '-'
}

// codes are a row's diet, habitat and migration letters. The diet is the
// trophic niche, or the coarser trophic level where the niche is not given.
func codes(r row) string {
	diet := letter(about.Diets, r.niche)
	if diet == '-' {
		switch r.level {
		case "Omnivore":
			diet = 'o'
		case "Scavenger":
			diet = 'c'
		}
	}
	return string([]byte{diet, letter(about.Habitats, r.habitat), letter(about.Migrations, r.m)})
}

// ---- the workbook ----

type workbook struct {
	z       *zip.ReadCloser
	files   map[string]*zip.File
	strings []string
	sheets  map[string]string // name -> file
}

func (w *workbook) close() { w.z.Close() }

func (w *workbook) decode(name string, v any) error {
	f, ok := w.files[name]
	if !ok {
		return fmt.Errorf("the workbook has no %s", name)
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	return xml.NewDecoder(r).Decode(v)
}

type richText struct {
	T    string   `xml:"t"`
	Runs []string `xml:"r>t"`
}

func (t richText) text() string { return t.T + strings.Join(t.Runs, "") }

func openBook(file string) (*workbook, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("the workbook cannot be read: %w", err)
	}
	w := &workbook{z: z, files: map[string]*zip.File{}, sheets: map[string]string{}}
	for _, f := range z.File {
		w.files[f.Name] = f
	}
	var shared struct {
		Items []richText `xml:"si"`
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			Rel  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		All []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	for name, v := range map[string]any{"xl/sharedStrings.xml": &shared, "xl/workbook.xml": &book, "xl/_rels/workbook.xml.rels": &rels} {
		if err := w.decode(name, v); err != nil {
			z.Close()
			return nil, err
		}
	}
	for _, s := range shared.Items {
		w.strings = append(w.strings, s.text())
	}
	for _, s := range book.Sheets {
		for _, r := range rels.All {
			if r.ID == s.Rel {
				w.sheets[s.Name] = path.Join("xl", strings.TrimPrefix(r.Target, "/xl/"))
			}
		}
	}
	return w, nil
}

type cell struct {
	Ref    string   `xml:"r,attr"`
	Type   string   `xml:"t,attr"`
	Value  string   `xml:"v"`
	Inline richText `xml:"is"`
}

// species reads one AVONET sheet, finding its columns by their names.
func (w *workbook) species(sheet, n string) ([]row, error) {
	f, ok := w.files[w.sheets[sheet]]
	if !ok {
		return nil, fmt.Errorf("the workbook has no sheet %s", sheet)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	dec := xml.NewDecoder(r)
	var head map[string]string // column name -> column letters
	var out []row
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "row" {
			continue
		}
		var x struct {
			Cells []cell `xml:"c"`
		}
		if err := dec.DecodeElement(&x, &start); err != nil {
			return nil, err
		}
		values := map[string]string{}
		for _, c := range x.Cells {
			v := c.Value
			switch c.Type {
			case "s":
				var i int
				if _, err := fmt.Sscan(v, &i); err != nil || i < 0 || i >= len(w.strings) {
					return nil, fmt.Errorf("sheet %s has a broken cell", sheet)
				}
				v = w.strings[i]
			case "inlineStr":
				v = c.Inline.text()
			}
			values[strings.TrimRight(c.Ref, "0123456789")] = strings.TrimSpace(v)
		}
		if head == nil {
			head = map[string]string{}
			for col, v := range values {
				head[v] = col
			}
			for _, need := range []string{"Species" + n, "Family" + n, "Habitat", "Migration", "Trophic.Level", "Trophic.Niche"} {
				if head[need] == "" {
					return nil, fmt.Errorf("sheet %s has no column %s", sheet, need)
				}
			}
			continue
		}
		get := func(name string) string {
			if v := values[head[name]]; head[name] != "" && v != "NA" {
				return v
			}
			return ""
		}
		out = append(out, row{name: get("Species" + n), family: get("Family" + n), avibase: get("Avibase.ID" + n),
			niche: get("Trophic.Niche"), level: get("Trophic.Level"), habitat: get("Habitat"), m: get("Migration")})
	}
	return out, nil
}
