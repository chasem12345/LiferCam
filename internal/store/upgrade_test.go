package store

// An update must keep everything: the databases in testdata are made as
// earlier versions made them (their tables word for word, with a few rows in
// each), and are opened with today's store.

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
)

type olderDatabase struct {
	file        string
	marks       bool // it has the owner's marks and feeder answers
	before26Dec bool // it has clips, kept visits, heard birds and changes
}

var olderDatabases = []olderDatabase{
	{file: "db-23dec-first.sql"},
	{file: "db-25dec-marks.sql", marks: true},
	{file: "db-26dec-before-sound.sql", marks: true, before26Dec: true},
}

const (
	oldRun1 = "20261223-150000-live"
	oldRun2 = "20261223-170000-live"
)

// makeOld builds the database of a fixture in a new data folder.
func makeOld(t *testing.T, file string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db := rawDB(t, dir)
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL;\n" + string(text)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func rawDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "lifercam.db"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// everyRow is each table's rows, only the columns in want (all of them when
// want is nil), with the columns it read.
func everyRow(t *testing.T, dir string, want map[string][]string) (rows map[string][]string, columns map[string][]string) {
	t.Helper()
	db := rawDB(t, dir)
	defer db.Close()
	strs := func(query string) []string {
		r, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var out []string
		for r.Next() {
			var s string
			if err := r.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	tables := strs(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite%'`)
	rows, columns = map[string][]string{}, map[string][]string{}
	for _, table := range tables {
		cols := want[table]
		if want == nil {
			cols = strs(fmt.Sprintf(`SELECT name FROM pragma_table_info('%s')`, table))
		} else if cols == nil {
			continue // a table the old version did not have
		}
		columns[table] = cols
		rows[table] = strs(fmt.Sprintf(`SELECT quote(%s) FROM %s ORDER BY 1`, strings.Join(cols, `)||','||quote(`), table))
	}
	return rows, columns
}

func TestAnOlderDatabaseKeepsEveryRowAndReadsTheSameAfterAnUpdate(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	next := day.AddDate(0, 0, 1)
	for _, old := range olderDatabases {
		t.Run(old.file, func(t *testing.T) {
			dir := makeOld(t, old.file)
			before, columns := everyRow(t, dir, nil)

			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { s.Close() }()

			visits, err := s.EffVisits("", day, next)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, v := range visits {
				ids = append(ids, v.ID)
				if v.Area != "" || v.NotBird != (old.marks && v.ID == "v-unknown") {
					t.Errorf("%s: area %q, not a bird %v", v.ID, v.Area, v.NotBird)
				}
				if wantClip := old.before26Dec && v.ID == "v-card"; (v.ClipFile != "") != wantClip || (v.ClipBytes != 0) != wantClip {
					t.Errorf("%s: clip %q %d", v.ID, v.ClipFile, v.ClipBytes)
				}
			}
			// A clip saved before there was a clip folder is with the pictures.
			for _, v := range visits {
				if v.ClipFile == "" {
					continue
				}
				if where, ok, err := s.ClipPlace(v.ClipFile); err != nil || !ok || where != "" {
					t.Errorf("%s: its clip is in %q, %v %v", v.ID, where, ok, err)
				}
			}
			if !slices.Equal(ids, []string{"v-wren", "v-unknown", "v-card"}) {
				t.Fatalf("the day's visits: %v", ids)
			}
			card := visits[2]
			if card.Species != "card" || card.P != 0.91 || card.Count != 1 || !card.Closed || card.End.Sub(card.Start) != 9*time.Second {
				t.Errorf("the cardinal: %+v", card)
			}
			// With no answer yet a named bird waits for one.
			if card.Counted != old.marks || card.Waiting == old.marks {
				t.Errorf("the cardinal counts %v, waits %v", card.Counted, card.Waiting)
			}

			v, tracks, ok, err := s.Visit(oldRun1, "v-card")
			if err != nil || !ok || len(tracks) != 1 || len(tracks[0].Shots) != 2 || tracks[0].Candidates[0].ID != "card" {
				t.Fatalf("the visit's pictures: %+v %v %v", tracks, ok, err)
			}
			if v.BestFile != tracks[0].Shots[0].File || tracks[0].Shots[0].Box != (core.Box{10, 20, 110, 220}) {
				t.Errorf("the best picture: %q, %+v", v.BestFile, tracks[0].Shots[0])
			}
			if loose, err := s.LooseTracks(oldRun1, day, next); err != nil || len(loose) != 1 || loose[0].Note != "too brief" {
				t.Errorf("the sighting that was not counted: %+v %v", loose, err)
			}
			if runs, err := s.Runs(10); err != nil || len(runs) != 3 {
				t.Errorf("runs: %v %v", runs, err)
			}
			if perf, err := s.LatestPerf(oldRun1); err != nil || len(perf) != 1 {
				t.Errorf("figures: %v %v", perf, err)
			}

			feeder, err := s.Feeder()
			if err != nil {
				t.Fatal(err)
			}
			mark, marked, err := s.MarkOf(oldRun1, "v-card")
			if err != nil {
				t.Fatal(err)
			}
			if old.marks {
				if feeder["card"].Answer != AnswerYes || feeder["house"].Answer != AnswerNever || !marked || mark.Verdict != VerdictRight {
					t.Errorf("the owner's answers: %+v %+v %v", feeder, mark, marked)
				}
			} else if len(feeder) != 0 || marked {
				t.Errorf("answers from nowhere: %+v %v", feeder, marked)
			}

			kept, err := s.Kept()
			if err != nil {
				t.Fatal(err)
			}
			heard, err := s.HeardRuns("", day, next)
			if err != nil {
				t.Fatal(err)
			}
			if old.before26Dec {
				if !kept[VisitRef{Run: oldRun1, ID: "v-card"}] || len(kept) != 1 {
					t.Errorf("kept for good: %v", kept)
				}
				if len(heard) != 2 || heard[0].Species != "jay" || heard[1].Species != "card" || heard[1].Windows != 3 {
					t.Fatalf("heard: %+v", heard)
				}
				for _, h := range heard {
					if h.SoundFile != "" || h.NotBird {
						t.Errorf("a bird heard before sounds were kept: %+v", h)
					}
				}
				if in, err := s.HeardIn("", day, next); err != nil || len(in) != 2 {
					t.Errorf("species heard: %+v %v", in, err)
				}
				if c, ok, err := s.ChangeByID(1); err != nil || !ok || c.Op.Kind != OpYes {
					t.Errorf("the answer that can be undone: %+v %v %v", c, ok, err)
				}
			} else if len(kept) != 0 || len(heard) != 0 {
				t.Errorf("kept %v, heard %v", kept, heard)
			}

			// Every row is as it was, and opening again changes nothing more.
			same := func() {
				t.Helper()
				after, _ := everyRow(t, dir, columns)
				for table, rows := range before {
					if !slices.Equal(after[table], rows) {
						t.Errorf("table %s changed:\n%v\nwas\n%v", table, after[table], rows)
					}
				}
			}
			same()
			_, once := everyRow(t, dir, nil)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if s, err = Open(dir); err != nil {
				t.Fatal(err)
			}
			same()
			if _, twice := everyRow(t, dir, nil); fmt.Sprint(once) != fmt.Sprint(twice) {
				t.Errorf("opening twice changed the tables:\n%v\n%v", once, twice)
			}

			// First, while the answer it holds still stands.
			if old.before26Dec {
				if u, err := s.UndoChange(1); err != nil || u.Left != 0 {
					t.Errorf("undoing an answer given before the update: %+v %v", u, err)
				}
				if fe, err := s.Feeder(); err != nil || fe["card"].Answer != "" {
					t.Errorf("after undoing it: %+v %v", fe, err)
				}
			}
			writeAfterAnUpdate(t, s, day.Add(20*time.Hour))
		})
	}
}

// writeAfterAnUpdate records a new run with a visit and a heard bird, and marks
// the visit.
func writeAfterAnUpdate(t *testing.T, s *Store, at time.Time) {
	t.Helper()
	run := NewRunID(at, "live")
	if err := s.BeginRun(Run{ID: run, Started: at, Mode: "live", Source: "Feeder"}); err != nil {
		t.Fatal(err)
	}
	tr := track(1, "Feeder", at, 8*time.Second, "card", 0.9)
	if err := s.SaveTrack(run, tr, ""); err != nil {
		t.Fatal(err)
	}
	visit := core.Visit{ID: "v-new", Camera: "Feeder", Species: "card", P: 0.9, Start: tr.Start, End: tr.End, Count: 1,
		Tracks: []int64{1}, Best: tr.Shots[0], Area: "Perch"}
	if err := s.SaveVisit(run, visit, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHeard(run, []Heard{{Camera: "Feeder", Species: "card", Start: at, End: at.Add(5 * time.Second), P: 0.9, Windows: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMark(run, "v-new", VerdictRight, "card"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.EffVisitByID(run, "v-new")
	if err != nil || !ok || got.Area != "Perch" || !got.Counted || got.BestFile == "" {
		t.Errorf("a new visit after the update: %+v %v %v", got, ok, err)
	}
}
