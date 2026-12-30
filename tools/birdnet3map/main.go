// Command birdnet3map makes birdnet3-avilist.json, the label map of the second
// sound model (internal/sound, v3.go): which of our species each of the
// model's outputs means, in the form of perch-avilist.json.
//
//	birdnet3map -labels LABELS.csv -names bird_names_v2026.json [-crosswalk FILE] -out birdnet3-avilist.json
//
// LABELS.csv is the model publisher's, one row per output in output order.
// A bird is matched by its scientific name. Everything that is not a bird
// (insects, frogs, mammals, engines, sirens) keeps its place with no species.
// -crosswalk is an optional hand-made list of species AviList has split (a
// JSON object from a scientific name to the names split off it; the
// maintainers use the one kept with LiferList's sound naming): where the model
// has no output of its own for a split-off species, the output of the species
// it came from means both.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// lumped is the birds the model names that our list holds under another
// species' name.
var lumped = map[string]string{
	// AviList has the Hooded Crow within the Carrion Crow.
	"Corvus cornix": "Corvus corone",
}

type label struct {
	ID   *string  `json:"id"`
	Also []string `json:"also,omitempty"`
}

type row struct{ sci, common, group string }

type report struct {
	outputs, birds, mapped, species int
	other                           map[string]int // outputs that are not birds, by group
	unmapped, also                  []string
}

func main() {
	labelsFile := flag.String("labels", "", "the model's labels CSV")
	namesFile := flag.String("names", "", "names file (bird_names_v2026.json)")
	crossFile := flag.String("crosswalk", "", "a list of split species, scientific name to the names split off it (optional)")
	out := flag.String("out", "", "the label map to write")
	flag.Parse()
	if *labelsFile == "" || *namesFile == "" || *out == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: birdnet3map -labels LABELS.csv -names NAMES.json [-crosswalk FILE] -out OUT.json")
		os.Exit(2)
	}
	if err := run(*labelsFile, *namesFile, *crossFile, *out, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "birdnet3map:", err)
		os.Exit(1)
	}
}

func run(labelsFile, namesFile, crossFile, out string, w io.Writer) error {
	raw, err := os.ReadFile(labelsFile)
	if err != nil {
		return err
	}
	rows, err := readLabels(raw)
	if err != nil {
		return err
	}
	var names struct {
		Edition string `json:"edition"`
		Birds   map[string]struct {
			Scientific string `json:"scientific"`
		} `json:"birds"`
	}
	if err := readJSON(namesFile, &names); err != nil {
		return err
	}
	ids := map[string]string{}
	for id, b := range names.Birds {
		if was, ok := ids[b.Scientific]; ok {
			return fmt.Errorf("%s and %s are both %s", was, id, b.Scientific)
		}
		ids[b.Scientific] = id
	}
	var cross struct {
		Also map[string]struct {
			Species []string `json:"species"`
		} `json:"also"`
	}
	if crossFile != "" {
		if err := readJSON(crossFile, &cross); err != nil {
			return err
		}
	}
	splits := map[string][]string{}
	for sci, e := range cross.Also {
		splits[sci] = e.Species
	}

	labels, r := build(rows, ids, splits)
	if names.Edition == "" || r.mapped == 0 {
		return errors.New("no edition in the names file, or no label is in it")
	}
	sum := sha256.Sum256(raw)
	file, err := format(names.Edition, hex.EncodeToString(sum[:]), labels)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, file, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(w, "outputs %d: %d birds, of which %d mapped (%d species with the split ones), %d not\n",
		r.outputs, r.birds, r.mapped, r.species, len(r.unmapped))
	groups := make([]string, 0, len(r.other))
	for g := range r.other {
		groups = append(groups, g)
	}
	slices.Sort(groups)
	fmt.Fprint(w, "not birds, left out:")
	for _, g := range groups {
		fmt.Fprintf(w, " %s %d", g, r.other[g])
	}
	fmt.Fprintln(w)
	for _, s := range r.unmapped {
		fmt.Fprintln(w, "  no species for", s)
	}
	for _, s := range r.also {
		fmt.Fprintln(w, "  also:", s)
	}
	return nil
}

// readLabels reads the publisher's CSV: the columns ix, scientific_name,
// common_name and taxon_group, with ix counting from 0 in output order.
func readLabels(raw []byte) ([]row, error) {
	recs, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\uFEFF")))).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) < 2 {
		return nil, errors.New("the labels file has no rows")
	}
	col := map[string]int{}
	for i, name := range recs[0] {
		col[strings.TrimSpace(name)] = i
	}
	for _, name := range []string{"ix", "scientific_name", "common_name", "taxon_group"} {
		if _, ok := col[name]; !ok {
			return nil, fmt.Errorf("the labels file has no column %q", name)
		}
	}
	rows := make([]row, len(recs)-1)
	for i, rec := range recs[1:] {
		// A row out of order would shift every later label.
		if rec[col["ix"]] != strconv.Itoa(i) {
			return nil, fmt.Errorf("the labels file: row %d has index %q", i, rec[col["ix"]])
		}
		rows[i] = row{rec[col["scientific_name"]], rec[col["common_name"]], rec[col["taxon_group"]]}
	}
	return rows, nil
}

// build gives every output its species. ids maps a scientific name to our id;
// splits is the crosswalk: a name to the names split off it.
func build(rows []row, ids map[string]string, splits map[string][]string) ([]label, report) {
	r := report{outputs: len(rows), other: map[string]int{}}
	own := map[string]bool{} // names that have an output of their own
	for _, x := range rows {
		own[x.sci] = true
	}
	species := map[string]bool{}
	labels := make([]label, len(rows))
	for j, x := range rows {
		if x.group != "Aves" {
			r.other[x.group]++
			continue
		}
		r.birds++
		sci := x.sci
		if to, ok := lumped[sci]; ok && ids[sci] == "" {
			sci = to
		}
		id, ok := ids[sci]
		if !ok {
			r.unmapped = append(r.unmapped, x.sci+" ("+x.common+")")
			continue
		}
		r.mapped++
		labels[j].ID = &id
		species[id] = true
		for _, other := range splits[x.sci] {
			also, ok := ids[other]
			// A label feeds at most two species (sound.ParseLabelMap).
			if own[other] || !ok || also == id || len(labels[j].Also) > 0 {
				continue
			}
			labels[j].Also = []string{also}
			species[also] = true
			r.also = append(r.also, x.sci+" also means "+other)
		}
	}
	r.species = len(species)
	return labels, r
}

// format writes the file as LiferList writes perch-avilist.json: one label a
// line, and the hash of the labels as compact JSON.
func format(edition, labelsSha256 string, labels []label) ([]byte, error) {
	compact, err := json.Marshal(labels)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(compact)
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\"edition\":%q,\"labelsSha256\":%q,\"mapSha8\":%q,\"labels\":[\n", edition, labelsSha256, hex.EncodeToString(sum[:4]))
	for j, l := range labels {
		line, err := json.Marshal(l)
		if err != nil {
			return nil, err
		}
		if j > 0 {
			b.WriteString(",\n")
		}
		b.Write(line)
	}
	b.WriteString("\n]}\n")
	return b.Bytes(), nil
}

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
