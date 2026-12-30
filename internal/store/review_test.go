package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/core"
)

// addVisit saves a one-track visit and returns its id.
func addVisit(t *testing.T, s *Store, run string, n int64, at time.Time, species string, p float64, cands []core.Candidate, note string) string {
	t.Helper()
	tr := track(n, "feeder", at, 8*time.Second, species, p)
	if cands != nil {
		tr.Candidates = cands
	}
	if err := s.SaveTrack(run, tr, note); err != nil {
		t.Fatal(err)
	}
	id := run + "-v" + string(rune('a'+n))
	v := core.Visit{ID: id, Camera: "feeder", Species: species, P: p, Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{n}, Best: tr.Shots[0]}
	if err := s.SaveVisit(run, v, true); err != nil {
		t.Fatal(err)
	}
	return id
}

func beginRun(t *testing.T, s *Store, at time.Time, mode string) string {
	t.Helper()
	id := NewRunID(at, mode)
	if err := s.BeginRun(Run{ID: id, Started: at, Mode: mode, Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	return id
}

func effByID(t *testing.T, s *Store, run, id string) EffVisit {
	t.Helper()
	e, ok, err := s.EffVisitByID(run, id)
	if err != nil || !ok {
		t.Fatalf("visit %s: ok=%v err=%v", id, ok, err)
	}
	return e
}

func TestMarksAndCounting(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := beginRun(t, s, t0, "live")
	a := addVisit(t, s, run, 1, t0, "card", 0.9, nil, "")
	b := addVisit(t, s, run, 2, t0.Add(time.Minute), "wren", 0.8, nil, "")
	u := addVisit(t, s, run, 3, t0.Add(2*time.Minute), "", 0, nil, "")

	// With no answers a named visit waits and is not counted.
	e := effByID(t, s, run, a)
	if e.Species != "card" || e.Counted || !e.Waiting {
		t.Fatalf("unanswered named visit: %+v", e)
	}
	if e = effByID(t, s, run, u); e.Species != "" || e.Counted || e.Waiting {
		t.Fatalf("unknown visit: %+v", e)
	}

	// Right marks the visit and answers yes for its species.
	if err := s.SetMark(run, a, VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	fe, _ := s.Feeder()
	if fe["card"].Answer != AnswerYes {
		t.Fatalf("right did not answer yes: %+v", fe)
	}
	if e = effByID(t, s, run, a); !e.Counted || e.Waiting {
		t.Fatalf("right visit: %+v", e)
	}

	// Renamed gives the species, counts, and answers yes for the new one.
	if err := s.SetMark(run, b, VerdictRenamed, "jay"); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); e.Species != "jay" || !e.Counted {
		t.Fatalf("renamed visit: %+v", e)
	}
	if fe, _ = s.Feeder(); fe["jay"].Answer != AnswerYes || fe["wren"].Answer != "" {
		t.Fatalf("rename answered wrongly: %+v", fe)
	}

	// Renamed to "I don't know": unknown, counts for nothing, still marked.
	if err := s.SetMark(run, b, VerdictRenamed, ""); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); e.Species != "" || e.Counted || e.Waiting || e.Mark == nil {
		t.Fatalf("renamed to unknown: %+v", e)
	}

	// Not a bird leaves every count.
	if err := s.SetMark(run, b, VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); !e.NotBird || e.Counted || e.Species != "" {
		t.Fatalf("not a bird: %+v", e)
	}

	// A mark can be cleared.
	if err := s.ClearMark(run, b); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); e.Mark != nil || e.Species != "wren" || !e.Waiting {
		t.Fatalf("cleared mark: %+v", e)
	}

	// A feeder yes counts every unmarked visit of the species.
	if err := s.SetFeeder("wren", AnswerYes); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); !e.Counted {
		t.Fatalf("feeder yes: %+v", e)
	}

	// A feeder never shows unmarked visits as unknown ("ruled out") but not hand-marked ones.
	if err := s.SetFeeder("wren", AnswerNever); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); e.Species != "" || e.RuledOut != "wren" || e.Counted {
		t.Fatalf("feeder never: %+v", e)
	}
	if err := s.SetMark(run, b, VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	if e = effByID(t, s, run, b); e.Species != "wren" || !e.Counted || e.RuledOut != "" {
		t.Fatalf("right beats never: %+v", e)
	}

	// Undo of an answer.
	if err := s.ClearFeeder("wren"); err != nil {
		t.Fatal(err)
	}
	if fe, _ = s.Feeder(); fe["wren"].Answer != "" {
		t.Fatalf("answer not cleared: %+v", fe)
	}
}

func TestMarkValidation(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := beginRun(t, s, t0, "live")
	a := addVisit(t, s, run, 1, t0, "card", 0.9, nil, "")
	if err := s.SetMark(run, a, "great", ""); !errors.Is(err, ErrBadInput) {
		t.Errorf("a made-up verdict gave %v", err)
	}
	if err := s.SetMark(run, a, VerdictRenamed, "x'; DROP TABLE marks;--"); !errors.Is(err, ErrBadInput) {
		t.Errorf("an odd species id gave %v", err)
	}
	if err := s.SetMark(run, "nope", VerdictRight, ""); !errors.Is(err, ErrNoVisit) {
		t.Errorf("a missing visit gave %v", err)
	}
	if err := s.SetFeeder("card", "maybe"); !errors.Is(err, ErrBadInput) {
		t.Errorf("a made-up answer gave %v", err)
	}
	if _, err := s.EffVisits("", time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
}

func TestADaySpansEveryLiveRun(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	r1 := beginRun(t, s, t0, "live")
	r2 := beginRun(t, s, t0.Add(4*time.Hour), "live")
	rep := beginRun(t, s, t0.Add(5*time.Hour), "replay")
	addVisit(t, s, r1, 1, t0.Add(time.Minute), "card", 0.9, nil, "")
	addVisit(t, s, r2, 1, t0.Add(4*time.Hour+time.Minute), "card", 0.9, nil, "")
	addVisit(t, s, rep, 1, t0.Add(5*time.Hour), "card", 0.9, nil, "")

	day, next := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	all, err := s.EffVisits("", day, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Run != r2 || all[1].Run != r1 {
		t.Fatalf("the day should hold both live runs' visits, newest first, and no replay: %+v", all)
	}
	one, _ := s.EffVisits(rep, day, next)
	if len(one) != 1 || one[0].Run != rep {
		t.Fatalf("one run: %+v", one)
	}
	// The same visit id in two runs is two visits; a mark belongs to one.
	if err := s.SetMark(r1, all[1].ID, VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if e := effByID(t, s, r2, all[0].ID); e.NotBird {
		t.Error("a mark leaked to another run")
	}
	first, last, ok, err := s.LiveSpan()
	if err != nil || !ok || !first.Equal(t0.Add(time.Minute)) || !last.Equal(t0.Add(4*time.Hour+time.Minute)) {
		t.Errorf("live span %v %v %v %v", first, last, ok, err)
	}
	if n, _ := s.LiveRunCount(); n != 2 {
		t.Errorf("live runs %d", n)
	}
}

func TestBulkAnswers(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	r1 := beginRun(t, s, t0, "live")
	r2 := beginRun(t, s, t0.Add(24*time.Hour), "live")
	c1 := addVisit(t, s, r1, 1, t0, "sparrow", 0.6, nil, "")
	c2 := addVisit(t, s, r2, 1, t0.Add(24*time.Hour), "sparrow", 0.6, nil, "")
	c3 := addVisit(t, s, r2, 2, t0.Add(25*time.Hour), "sparrow", 0.6, nil, "")
	if err := s.SetMark(r2, c3, VerdictRight, ""); err != nil { // by hand: left alone
		t.Fatal(err)
	}
	n, err := s.RenameNamed("sparrow", "siskin")
	if err != nil || n != 2 {
		t.Fatalf("renamed %d, %v", n, err)
	}
	for _, x := range []struct{ run, id string }{{r1, c1}, {r2, c2}} {
		if e := effByID(t, s, x.run, x.id); e.Species != "siskin" || !e.Counted {
			t.Errorf("%s: %+v", x.id, e)
		}
	}
	if e := effByID(t, s, r2, c3); e.Species != "sparrow" {
		t.Errorf("a hand-marked visit was renamed: %+v", e)
	}

	// Sightings never recorded in the state wait for a yes.
	w1 := addVisit(t, s, r1, 5, t0.Add(time.Hour), "", 0, []core.Candidate{{ID: "rare", P: 0.6}, {ID: "common", P: 0.2}}, "never recorded in US-OK")
	w2 := addVisit(t, s, r2, 5, t0.Add(26*time.Hour), "", 0, []core.Candidate{{ID: "rare", P: 0.5}}, "never recorded in US-OK")
	w3 := addVisit(t, s, r2, 6, t0.Add(27*time.Hour), "", 0, []core.Candidate{{ID: "other", P: 0.5}}, "never recorded in US-OK")
	addVisit(t, s, r2, 7, t0.Add(28*time.Hour), "", 0, []core.Candidate{{ID: "plain", P: 0.5}}, "") // no note: not waiting
	w, err := s.WaitingSightings()
	if err != nil || len(w) != 3 {
		t.Fatalf("waiting %+v %v", w, err)
	}
	if w[0].Ref != (VisitRef{r1, w1}) || w[0].Guess != "rare" || w[0].P != 0.6 {
		t.Errorf("first waiting: %+v", w[0])
	}
	// "Yes, it comes here" renames those visits to the species and answers yes.
	if n, err = s.RenameWaiting("rare", "rare"); err != nil || n != 2 {
		t.Fatalf("confirmed %d, %v", n, err)
	}
	for _, x := range []struct{ run, id string }{{r1, w1}, {r2, w2}} {
		if e := effByID(t, s, x.run, x.id); e.Species != "rare" || !e.Counted {
			t.Errorf("%s: %+v", x.id, e)
		}
	}
	if e := effByID(t, s, r2, w3); e.Species != "" || e.Mark != nil {
		t.Errorf("another guess was touched: %+v", e)
	}
	if w, _ = s.WaitingSightings(); len(w) != 1 || w[0].Guess != "other" {
		t.Errorf("still waiting: %+v", w)
	}
	// "No, I don't know" marks the visit as unknown and it stops waiting.
	if n, err = s.RenameWaiting("other", ""); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if e := effByID(t, s, r2, w3); e.Species != "" || e.Mark == nil || e.Counted {
		t.Errorf("unknown by hand: %+v", e)
	}
	if w, _ = s.WaitingSightings(); len(w) != 0 {
		t.Errorf("nothing should wait: %+v", w)
	}
	cs, err := s.CandidatesOf(r1, w1)
	if err != nil || len(cs) != 2 || cs[0].ID != "rare" {
		t.Errorf("candidates %+v %v", cs, err)
	}
}

// A database made before the marks existed opens, and gets the new tables.
func TestOldDatabaseOpens(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "lifercam.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE runs (id TEXT PRIMARY KEY, started_ms INTEGER NOT NULL, ended_ms INTEGER, mode TEXT NOT NULL, source TEXT NOT NULL, settings TEXT NOT NULL DEFAULT '');
		CREATE TABLE visits (run TEXT NOT NULL, id TEXT NOT NULL, camera TEXT NOT NULL, species TEXT NOT NULL DEFAULT '', p REAL NOT NULL DEFAULT 0,
		  start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL, count INTEGER NOT NULL, closed INTEGER NOT NULL DEFAULT 0,
		  best_file TEXT NOT NULL DEFAULT '', tracks_n INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (run, id));
		INSERT INTO runs VALUES ('r1', 1000, NULL, 'live', 'feeder', '');
		INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count) VALUES ('r1', 'v1', 'feeder', 'card', 0.9, 2000, 3000, 1);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("an old database does not open: %v", err)
	}
	defer s.Close()
	e, ok, err := s.EffVisitByID("r1", "v1")
	if err != nil || !ok || e.Species != "card" || !e.Waiting {
		t.Fatalf("old visit: %+v %v %v", e, ok, err)
	}
	if err := s.SetMark("r1", "v1", VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
}

func TestWaitingNamed(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	run := beginRun(t, s, t0, "live")
	rep := beginRun(t, s, t0.Add(time.Hour), "replay")
	addVisit(t, s, run, 1, t0, "card", 0.5, nil, "")
	addVisit(t, s, run, 2, t0.Add(time.Hour), "card", 0.9, nil, "")
	addVisit(t, s, run, 3, t0.Add(2*time.Hour), "wren", 0.7, nil, "")
	addVisit(t, s, rep, 1, t0, "owl", 0.7, nil, "") // replays are never asked about
	w, err := s.WaitingNamed(2)
	if err != nil || len(w) != 2 {
		t.Fatalf("%+v %v", w, err)
	}
	if w[0].Species != "card" || w[0].Visits != 2 || w[0].BestP != 0.9 || len(w[0].Pictures) != 2 || w[0].Pictures[0].P != 0.9 {
		t.Errorf("first: %+v", w[0])
	}
	if !w[0].First.Equal(t0) || !w[0].Last.Equal(t0.Add(time.Hour+8*time.Second)) {
		t.Errorf("times %v %v", w[0].First, w[0].Last)
	}
	// An answer, either way, ends the asking.
	s.SetFeeder("card", AnswerYes)
	s.SetFeeder("wren", AnswerNever)
	if w, _ = s.WaitingNamed(2); len(w) != 0 {
		t.Errorf("still waiting: %+v", w)
	}
}
