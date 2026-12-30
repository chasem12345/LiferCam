package store

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// waitingByReadingAll is how the waiting species were counted before: one
// query that reads every visit. The tests hold the new way against it.
func waitingByReadingAll(t *testing.T, s *Store) []WaitNamed {
	t.Helper()
	rows, err := s.db.Query(`SELECT v.species, COUNT(*), MAX(v.count), MIN(v.start_ms), MAX(v.end_ms), MAX(v.p)
		FROM visits v LEFT JOIN marks m ON m.run=v.run AND m.visit_id=v.id
		WHERE v.run IN ` + liveRuns + ` AND v.species<>'' AND m.verdict IS NULL
		  AND v.species NOT IN (SELECT species FROM feeder)
		GROUP BY v.species ORDER BY COUNT(*) DESC, v.species`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []WaitNamed
	for rows.Next() {
		var w WaitNamed
		var a, b int64
		if err := rows.Scan(&w.Species, &w.Visits, &w.MaxCount, &a, &b, &w.BestP); err != nil {
			t.Fatal(err)
		}
		w.First, w.Last = fromMS(a), fromMS(b)
		out = append(out, w)
	}
	return out
}

// fillVisits makes visits of `species` species over live runs and one replay,
// some unnamed, some marked, and answers for all but every `waitEvery`th
// species.
func fillVisits(t *testing.T, s *Store, visits, species, runs, waitEvery int) {
	t.Helper()
	r := rand.New(rand.NewSource(7))
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for i := range runs {
		mode := "live"
		if i == runs-1 {
			mode = "replay"
		}
		must(`INSERT INTO runs (id, started_ms, mode, source) VALUES (?,?,?,'feeder')`, fmt.Sprintf("r%03d", i), i, mode)
	}
	t0 := time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC).UnixMilli()
	for i := range visits {
		run, id := fmt.Sprintf("r%03d", i*runs/visits), fmt.Sprintf("v%06d", i)
		// A few common species and a long tail, as at a feeder.
		sp := fmt.Sprintf("sp%03d", int(float64(species)*r.Float64()*r.Float64()))
		if r.Intn(12) == 0 {
			sp = "" // not named
		}
		at := t0 + int64(i)*175_000
		must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file) VALUES (?,?,'feeder',?,?,?,?,?,1,?)`,
			run, id, sp, 0.5+r.Float64()/2, at, at+8000, 1+r.Intn(3), run+"/feeder/"+id+".jpg")
		if r.Intn(9) == 0 {
			must(`INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES (?,?,?,?,?)`, run, id, VerdictRight, sp, at)
		}
	}
	for i := range species {
		if i%waitEvery != 0 {
			must(`INSERT INTO feeder (species, answer, at_ms) VALUES (?,?,?)`, fmt.Sprintf("sp%03d", i), AnswerYes, t0)
		}
	}
	// One species whose every visit has a mark, and one seen in the replay alone.
	must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file) VALUES ('r000','marked','feeder','all-marked',0.9,1,2,1,1,'x.jpg')`)
	must(`INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES ('r000','marked',?,'all-marked',1)`, VerdictNotBird)
	must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file) VALUES (?,'replayed','feeder','replay-only',0.9,1,2,1,1,'y.jpg')`, fmt.Sprintf("r%03d", runs-1))
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want []WaitNamed) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d species waiting, want %d", len(got), len(want))
	}
	for i := range want {
		g := got[i]
		g.Pictures = nil
		if !reflect.DeepEqual(g, want[i]) {
			t.Fatalf("species %d: %+v, want %+v", i, g, want[i])
		}
	}
}

func TestTheWaitingSpeciesAreTheSameAsWhenEveryVisitWasRead(t *testing.T) {
	s := open(t)
	if w, err := s.WaitingNamed(2); err != nil || len(w) != 0 {
		t.Fatalf("an empty box: %+v %v", w, err)
	}
	fillVisits(t, s, 4000, 60, 12, 4)
	want := waitingByReadingAll(t, s)
	if len(want) < 10 {
		t.Fatalf("the made-up days have only %d species waiting", len(want))
	}
	got, err := s.WaitingNamed(2)
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, want)
	for _, w := range got {
		if w.Species == "all-marked" || w.Species == "replay-only" || w.Species == "" || len(w.Pictures) == 0 || len(w.Pictures) > 2 {
			t.Errorf("%+v", w)
		}
	}
}

// TestTheWaitingSpeciesOnAYear times it on 180,000 visits of 300 species with
// 6 still waiting. Slow to set up, so only when asked:
// LIFERCAM_YEAR=1 go test -run WaitingSpeciesOnAYear -v ./internal/store
func TestTheWaitingSpeciesOnAYear(t *testing.T) {
	if !yearAsked() {
		t.Skip("set LIFERCAM_YEAR=1 to time the waiting species on a year of visits")
	}
	s := open(t)
	fillVisits(t, s, 180_000, 300, 400, 50)
	timed := func(f func()) time.Duration {
		best := time.Hour
		for range 5 {
			t0 := time.Now()
			f()
			best = min(best, time.Since(t0))
		}
		return best
	}
	var want, got []WaitNamed
	before := timed(func() { want = waitingByReadingAll(t, s) })
	after := timed(func() {
		var err error
		if got, err = s.WaitingNamed(4); err != nil {
			t.Fatal(err)
		}
	})
	same(t, got, want)
	t.Logf("%d species waiting of 300, 180,000 visits: reading every visit %v, through the index %v (with their pictures)", len(got), before.Round(100*time.Microsecond), after.Round(100*time.Microsecond))
	if after > before {
		t.Errorf("the new way is slower: %v against %v", after, before)
	}
}
