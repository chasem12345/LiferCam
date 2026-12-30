package web

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"lifercam/internal/store"
)

// Saving pictures and lists from the page as files.

// isoTime is ISO 8601 with the offset written out, "+00:00" rather than "Z".
const isoTime = "2006-01-02T15:04:05-07:00"

// fileWord keeps only letters, digits and dots, with one dash for each run of
// anything else.
func fileWord(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.'
	})
	return strings.Trim(strings.Join(words, "-"), ".")
}

// pictureNames gives the names a visit's pictures are saved under: the species,
// the date and the time. Two taken in the same second get a number.
func (s *Server) pictureNames(species string) func(time.Time) string {
	name := "unnamed"
	if species != "" {
		if w := fileWord(s.name(species)); w != "" {
			name = w
		}
	}
	used := map[string]int{}
	return func(t time.Time) string {
		base := name + "-" + t.In(s.loc()).Format("2006-01-02-15.04.05")
		used[base]++
		if n := used[base]; n > 1 {
			base += "-" + strconv.Itoa(n)
		}
		return base + ".jpg"
	}
}

// safeCell keeps a spreadsheet from running a cell as a formula.
func safeCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func sendCSV(w http.ResponseWriter, name string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	// The mark tells Excel the file is UTF-8, so accented names read right.
	io.WriteString(w, "\uFEFF") //nolint:errcheck // the reader went away
	c := csv.NewWriter(w)
	for _, row := range rows {
		for i := range row {
			row[i] = safeCell(row[i])
		}
		c.Write(row) //nolint:errcheck // Flush's error is the same
	}
	c.Flush()
}

// listCSV is the Feeder list as a file.
func (s *Server) listCSV(w http.ResponseWriter, r *http.Request) {
	visits, err := s.Store.EffVisits("", time.Time{}, time.Time{})
	if err != nil {
		fail(w, err)
		return
	}
	days := map[string]map[string]bool{}
	for _, e := range visits {
		if !e.Counted {
			continue
		}
		if days[e.Species] == nil {
			days[e.Species] = map[string]bool{}
		}
		days[e.Species][e.Start.In(s.loc()).Format(dayFormat)] = true
	}
	rows := [][]string{{"common name", "scientific name", "visits", "days seen", "most at once", "first seen", "last seen"}}
	for _, sp := range s.speciesOf(visits) {
		rows = append(rows, []string{sp.Name, sp.Sci, strconv.Itoa(sp.Visits), strconv.Itoa(len(days[sp.id])), strconv.Itoa(sp.MaxCount),
			sp.firstT.In(s.loc()).Format(isoTime), sp.lastT.In(s.loc()).Format(isoTime)})
	}
	sendCSV(w, "lifercam-feeder-list-"+s.now().In(s.loc()).Format(dayFormat)+".csv", rows)
}

// dayCSV is one day's visits as a file, oldest first.
func (s *Server) dayCSV(w http.ResponseWriter, r *http.Request) {
	run, ok, err := s.runParam(r)
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	day, err := time.ParseInLocation(dayFormat, r.URL.Query().Get("day"), s.loc())
	if err != nil {
		http.Error(w, "LiferCam needs a day written like 2026-12-25.", http.StatusBadRequest)
		return
	}
	visits, err := s.Store.EffVisits(run.ID, day, day.AddDate(0, 0, 1))
	if err != nil {
		fail(w, err)
		return
	}
	kept, err := s.Store.Kept()
	if err != nil {
		fail(w, err)
		return
	}
	yesNo := map[bool]string{true: "yes", false: "no"}
	marked := map[string]string{store.VerdictRight: "right", store.VerdictRenamed: "renamed", store.VerdictNotBird: "not a bird", store.VerdictUnclear: "cannot tell"}
	rows := [][]string{{"start", "end", "seconds", "common name", "scientific name", "how sure", "most at once", "camera", "counted", "marked", "kept", "area"}}
	for i := len(visits) - 1; i >= 0; i-- {
		e := visits[i]
		var name, sure, mark string
		if e.Species != "" {
			name, sure = s.name(e.Species), fmt.Sprintf("%.2f", effP(e))
		}
		if e.Mark != nil {
			mark = marked[e.Mark.Verdict]
		}
		rows = append(rows, []string{e.Start.In(s.loc()).Format(isoTime), e.End.In(s.loc()).Format(isoTime),
			strconv.Itoa(int(math.Round(e.End.Sub(e.Start).Seconds()))), name, s.sci(e.Species), sure,
			strconv.Itoa(e.Count), e.Camera, yesNo[e.Counted], mark, yesNo[kept[store.VisitRef{Run: e.Run, ID: e.ID}]], e.Area})
	}
	sendCSV(w, "lifercam-day-"+day.Format(dayFormat)+".csv", rows)
}
