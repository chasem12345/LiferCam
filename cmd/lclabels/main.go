// Command lclabels writes every label the owner has given (marks on visits,
// from the Label page or any other) as a TSV file, the answer key for judging
// bird finders and namers on this feeder. It only reads the database.
//
//	lclabels -out FILE [-data FOLDER] [-config FILE]
//
// The columns are: run, visit, camera, time, namer (the species id the program
// stored, empty for none), p, label (a species id, "notbird", "unclear" or
// "unknown"), from ("label": given on the Label page; "label-changed": drawn
// there and changed since; "other": given on another page), drawn ("unsure" or
// "sure" for a visit the Label page drew), labelled (when) and pictures (full
// paths, the best first, separated by "|").
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "lclabels:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		out     = flag.String("out", "", "the file to write")
		dataDir = flag.String("data", "", "folder with the database and pictures (default from the settings)")
		cfgPath = flag.String("config", "", "settings file (default "+config.DefaultPath+")")
	)
	flag.Parse()
	if *out == "" {
		return errors.New("say where to write with -out FILE")
	}
	dir := config.Expand(*dataDir)
	if *dataDir == "" {
		cfg, err := config.Load(*cfgPath, true)
		if err != nil {
			return err
		}
		dir = cfg.Data
	}
	st, err := store.OpenReadOnly(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	labels, err := st.Labels()
	if err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	err = write(f, labels, time.Local)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		fmt.Printf("%d labels written to %s\n", len(labels), *out)
	}
	return err
}

// label is what a mark says the visit was.
func label(l store.Label) string {
	switch {
	case l.Verdict == store.VerdictRight:
		return l.Name
	case l.Verdict != store.VerdictRenamed:
		return l.Verdict // notbird, unclear
	case l.Species == "":
		return "unknown"
	}
	return l.Species
}

func write(w io.Writer, labels []store.Label, loc *time.Location) error {
	const isoTime = "2006-01-02T15:04:05-07:00"
	b := bufio.NewWriter(w)
	plain := strings.NewReplacer("\t", " ", "\n", " ", "\r", " ")
	line := func(cells ...string) {
		for i := range cells {
			cells[i] = plain.Replace(cells[i])
		}
		b.WriteString(strings.Join(cells, "\t") + "\n") //nolint:errcheck // Flush's error is the same
	}
	line("run", "visit", "camera", "time", "namer", "p", "label", "from", "drawn", "labelled", "pictures")
	for _, l := range labels {
		line(l.Run, l.ID, l.Camera, l.Start.In(loc).Format(isoTime), l.Name, fmt.Sprintf("%.4f", l.P),
			label(l), l.From, l.Drawn, l.At.In(loc).Format(isoTime), strings.Join(l.Pictures, "|"))
	}
	return b.Flush()
}
