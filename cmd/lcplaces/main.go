// Command lcplaces makes and inspects the place pack: the state and month
// tables of every area LiferList covers, in one file that ships with the
// program.
//
//	lcplaces pack -in FOLDER -out FILE
//	lcplaces show FILE [-country US -state US-OK -month 12]
//
// pack reads the saved answers (counts-*.json, the files lccounts writes) in
// FOLDER and checks that they agree with each other before it writes anything.
// show says what is inside a pack and, for one place, what that place holds.
// Neither touches the network.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/config"
)

const usage = `usage:
  lcplaces pack -in FOLDER -out FILE
  lcplaces show FILE [-country US] [-state US-OK] [-month 12]`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now))
}

func run(args []string, stdout, stderr io.Writer, now func() time.Time) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "pack":
		err = doPack(args[1:], stdout, now)
	case "show":
		err = doShow(args[1:], stdout)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var u usageError
	switch {
	case errors.As(err, &u):
		fmt.Fprintln(stderr, "lcplaces:", u.msg)
		fmt.Fprintln(stderr, usage)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, "lcplaces:", err)
		return 1
	}
	return 0
}

type usageError struct{ msg string }

func (u usageError) Error() string { return u.msg }

func newFlags(name string) (*flag.FlagSet, *strings.Builder) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var sink strings.Builder
	fs.SetOutput(&sink)
	return fs, &sink
}

func doPack(args []string, out io.Writer, now func() time.Time) error {
	fs, sink := newFlags("pack")
	in := fs.String("in", "", "folder with the saved answers (counts-*.json)")
	dest := fs.String("out", "", "the pack file to write")
	if err := fs.Parse(args); err != nil {
		return usageError{strings.TrimSpace(sink.String())}
	}
	if *in == "" || *dest == "" || fs.NArg() != 0 {
		return usageError{"pack needs -in and -out"}
	}
	dir, file := config.Expand(*in), config.Expand(*dest)
	sum, st, err := birdid.WritePlacesFile(dir, file, now())
	if err != nil {
		return err
	}
	fi, err := os.Stat(file)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Packed %d answer files: %d answers, %d country lists, %d tables (%d species rows), %d species ids, edition %s.\n",
		sum.Files, sum.Answers, sum.Countries, st.Tables, st.Rows, sum.Species, sum.Edition)
	fmt.Fprintf(out, "Credit text taken from %s.\n", sum.CreditFrom)
	fmt.Fprintf(out, "Wrote %s (%d bytes) and read it back.\n", file, fi.Size())
	p, err := birdid.OpenPlaces(file)
	if err != nil {
		return err
	}
	listGaps(out, p)
	return nil
}

// monthSpans writes months as "1-3,5,7-12".
func monthSpans(months []int) string {
	var parts []string
	for i := 0; i < len(months); {
		j := i
		for j+1 < len(months) && months[j+1] == months[j]+1 {
			j++
		}
		if j > i {
			parts = append(parts, fmt.Sprintf("%d-%d", months[i], months[j]))
		} else {
			parts = append(parts, strconv.Itoa(months[i]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

func missingMonths(have []int) []int {
	in := map[int]bool{}
	for _, m := range have {
		in[m] = true
	}
	var out []int
	for m := 1; m <= 12; m++ {
		if !in[m] {
			out = append(out, m)
		}
	}
	return out
}

// listGaps says which covered areas have no answer or only some months. It
// never fails: a pack with gaps works, those places just have no counts.
func listGaps(out io.Writer, p *birdid.Places) {
	have := map[string][]int{}
	for _, a := range p.Areas() {
		have[a.Name()] = a.Months
	}
	var lines []string
	covered := map[string]bool{}
	for _, c := range birdid.CoveredPlaces() {
		name := c.Country
		if c.State != "" {
			name = c.State
		}
		covered[name] = true
		months, ok := have[name]
		switch {
		case !ok:
			lines = append(lines, name+": no months")
		case len(months) < 12:
			lines = append(lines, fmt.Sprintf("%s: months %s missing", name, monthSpans(missingMonths(months))))
		}
	}
	if len(lines) == 0 {
		fmt.Fprintf(out, "All %d covered areas have all 12 months.\n", len(birdid.CoveredPlaces()))
	} else {
		fmt.Fprintf(out, "%d of %d covered areas are missing something (not an error):\n", len(lines), len(birdid.CoveredPlaces()))
		for _, l := range lines {
			fmt.Fprintln(out, "  "+l)
		}
	}
	var extra []string
	for name := range have {
		if !covered[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	if len(extra) > 0 {
		fmt.Fprintf(out, "In the pack but not in the covered list: %s\n", strings.Join(extra, ", "))
	}
}

func doShow(args []string, out io.Writer) error {
	var file string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		file, args = args[0], args[1:]
	}
	fs, sink := newFlags("show")
	country := fs.String("country", "", "show one place: its country (US)")
	state := fs.String("state", "", "its state (US-OK); empty for the country alone")
	month := fs.Int("month", 0, "its month, 1 to 12")
	if err := fs.Parse(args); err != nil {
		return usageError{strings.TrimSpace(sink.String())}
	}
	if file == "" && fs.NArg() == 1 {
		file = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return usageError{"show takes one file"}
	}
	if file == "" {
		return usageError{"show needs the pack file"}
	}
	file = config.Expand(file)
	p, err := birdid.OpenPlaces(file)
	if err != nil {
		return err
	}
	st, err := p.Verify()
	if err != nil {
		return err
	}
	fi, _ := os.Stat(file)
	answers, tables, species := p.Answers()
	fmt.Fprintf(out, "%s: %d bytes, format %d, edition %s, built %s\n", filepath.Base(file), fi.Size(), birdid.PlacesFormat, p.Edition(), p.Built().Format(time.RFC3339))
	fmt.Fprintf(out, "%d answers, %d country lists, %d distinct tables (%d species rows), %d species ids\n", answers, st.Countries, tables, st.Rows, species)
	if *country == "" && *state == "" && *month == 0 {
		fmt.Fprintln(out, "\nAreas and months:")
		for _, a := range p.Areas() {
			fmt.Fprintf(out, "  %-8s %s\n", a.Name(), monthSpans(a.Months))
		}
		fmt.Fprintln(out)
		listGaps(out, p)
		fmt.Fprintf(out, "\nCredit:\n\n%s\n", p.Credit().Text())
		return nil
	}
	if *country == "" || *month == 0 {
		return usageError{"to show one place give -country and -month (and -state for a state)"}
	}
	c, err := p.Counts(*country, *state, *month)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s (from %s)\n", c.Describe(), p.Source(*country, *state, *month))
	fmt.Fprintf(out, "  country list: %d species\n", len(c.List))
	for _, t := range []struct {
		name string
		t    *birdid.CountsTable
	}{{"state, this month", c.Tables.StateMonth}, {"country, this month", c.Tables.CountryMonth}, {"state, all year", c.Tables.StateYear}, {"country, all year", c.Tables.CountryYear}} {
		if t.t == nil || !(t.t.N > 0) {
			fmt.Fprintf(out, "  %-20s none\n", t.name)
			continue
		}
		fmt.Fprintf(out, "  %-20s %.0f records, %d species\n", t.name, t.t.N, len(t.t.Records))
	}
	return nil
}
