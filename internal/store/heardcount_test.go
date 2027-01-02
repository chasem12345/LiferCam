package store

import (
	"testing"
	"time"
)

// counted lists the species of the counted detections heard, one entry each.
func counted(t *testing.T, s *Store) map[string]int {
	t.Helper()
	out := map[string]int{}
	if err := s.EachHeard(time.Time{}, time.Time{}, func(c Counted) { out[c.Species]++ }); err != nil {
		t.Fatal(err)
	}
	return out
}

func waitingHeard(t *testing.T, s *Store) map[string]int {
	t.Helper()
	w, err := s.WaitingHeard(2)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, h := range w {
		out[h.Species] = h.Times
	}
	return out
}

// heardSet saves: wren twice and jay once (live), a held crane, an owl taken
// out, a crow ruled out and a kite heard only in a replay.
func heardSet(t *testing.T, s *Store) (t0 time.Time, live string) {
	t.Helper()
	t0 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	live = beginRun(t, s, t0, "live")
	replay := beginRun(t, s, t0.Add(time.Hour), "replay")
	held := heardRun("feeder", "crane", t0.Add(3*time.Minute), 5*time.Second)
	held.Held = true
	if err := s.SaveHeard(live, []Heard{heardRun("feeder", "wren", t0, 5*time.Second), heardRun("feeder", "wren", t0.Add(time.Minute), 5*time.Second),
		heardRun("feeder", "jay", t0.Add(2*time.Minute), 5*time.Second), held, heardRun("feeder", "owl", t0.Add(4*time.Minute), 5*time.Second),
		heardRun("feeder", "crow", t0.Add(5*time.Minute), 5*time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHeard(replay, []Heard{heardRun("feeder", "kite", t0, 5*time.Second)}); err != nil {
		t.Fatal(err)
	}
	owl, err := s.HeardRuns(live, t0.Add(4*time.Minute), t0.Add(4*time.Minute+time.Second))
	if err != nil || len(owl) != 1 {
		t.Fatal(owl, err)
	}
	if err := s.SetNotBird(owl[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFeeder("crow", AnswerNever); err != nil {
		t.Fatal(err)
	}
	return t0, live
}

func TestASpeciesHeardCountsOnlyOnceItIsAnsweredYes(t *testing.T) {
	s := open(t)
	heardSet(t, s)
	if c := counted(t, s); len(c) != 0 {
		t.Errorf("counted with no yes: %v", c)
	}
	if w := waitingHeard(t, s); len(w) != 2 || w["wren"] != 2 || w["jay"] != 1 {
		t.Errorf("waiting: %v", w)
	}
	wren, ok, err := s.HeardOf("wren")
	if err != nil || !ok || wren.Times != 2 || wren.Counted {
		t.Errorf("the wren, a detection that waits: %+v %v %v", wren, ok, err)
	}
	for _, id := range []string{"crane", "owl", "crow", "kite"} {
		if _, ok, _ := s.HeardOf(id); ok {
			t.Errorf("%s is a detection", id)
		}
	}
	// A yes makes it count; held, taken out, ruled out and replayed never do.
	for _, id := range []string{"wren", "crane", "owl", "kite"} {
		if err := s.SetFeeder(id, AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
	if c := counted(t, s); len(c) != 1 || c["wren"] != 2 {
		t.Errorf("counted after the yes: %v", c)
	}
	if w := waitingHeard(t, s); len(w) != 1 || w["jay"] != 1 {
		t.Errorf("waiting after the yes: %v", w)
	}
	if wren, _, _ = s.HeardOf("wren"); !wren.Counted {
		t.Error("the wren does not count after the yes")
	}
}

func TestTheOneTimeYesAnswersOnlySpeciesAlreadyHeard(t *testing.T) {
	s := open(t)
	t0, live := heardSet(t, s)
	if err := s.SetFeeder("jay", AnswerYes); err != nil { // answered before
		t.Fatal(err)
	}
	n, ran, err := s.AnswerHeardOnce()
	if err != nil || !ran || n != 1 {
		t.Fatalf("first start: %d %v %v", n, ran, err)
	}
	f, err := s.Feeder()
	if err != nil {
		t.Fatal(err)
	}
	if f["wren"].Answer != AnswerYes || f["jay"].Answer != AnswerYes || f["crow"].Answer != AnswerNever {
		t.Errorf("answers: %+v", f)
	}
	for _, id := range []string{"crane", "owl", "kite"} {
		if _, has := f[id]; has {
			t.Errorf("%s, no detection of a live run, was answered", id)
		}
	}
	// Once only: a species heard later waits.
	if err := s.SaveHeard(live, []Heard{heardRun("feeder", "tit", t0.Add(time.Hour), 5*time.Second)}); err != nil {
		t.Fatal(err)
	}
	if n, ran, err = s.AnswerHeardOnce(); err != nil || ran || n != 0 {
		t.Errorf("second start: %d %v %v", n, ran, err)
	}
	if w := waitingHeard(t, s); len(w) != 1 || w["tit"] != 1 {
		t.Errorf("waiting: %v", w)
	}

	// A new database has nothing to answer, and is done all the same.
	fresh := open(t)
	if n, ran, err = fresh.AnswerHeardOnce(); err != nil || !ran || n != 0 {
		t.Errorf("fresh: %d %v %v", n, ran, err)
	}
	heardSet(t, fresh)
	if n, ran, _ = fresh.AnswerHeardOnce(); ran || n != 0 {
		t.Error("the one-time step ran twice")
	}
	if w := waitingHeard(t, fresh); len(w) != 2 {
		t.Errorf("fresh waiting: %v", w)
	}
}

func TestANoForAHeardSpeciesTakesOutItsSoundsAndIsUndone(t *testing.T) {
	s := open(t)
	t0, live := heardSet(t, s)
	c, err := s.ApplyChange(Op{Kind: OpHeardNo, From: "wren"})
	if err != nil || c.Heard != 2 || c.Visits != 0 {
		t.Fatalf("no: %+v %v", c, err)
	}
	if _, ok, _ := s.HeardOf("wren"); ok {
		t.Error("the wren's sounds are still detections")
	}
	if w := waitingHeard(t, s); len(w) != 1 {
		t.Errorf("waiting: %v", w)
	}
	if f, _ := s.Feeder(); f["wren"].Answer != "" {
		t.Error("a plain no answered the feeder")
	}
	// One sound put back by hand since is left as it is.
	runs, err := s.HeardRuns(live, t0, t0.Add(time.Second))
	if err != nil || len(runs) != 1 || !runs[0].NotBird {
		t.Fatal(runs, err)
	}
	if err := s.SetNotBird(runs[0].ID, false); err != nil {
		t.Fatal(err)
	}
	u, err := s.UndoChange(c.ID)
	if err != nil || u.Heard != 1 || u.Left != 1 {
		t.Errorf("undo: %+v %v", u, err)
	}
	if w, _, _ := s.HeardOf("wren"); w.Times != 2 {
		t.Errorf("after the undo: %+v", w)
	}

	// No and never: the answer and the sounds both come back on undo.
	if c, err = s.ApplyChange(Op{Kind: OpHeardNo, From: "wren", Never: true}); err != nil || c.Heard != 2 {
		t.Fatal(c, err)
	}
	if f, _ := s.Feeder(); f["wren"].Answer != AnswerNever {
		t.Error("never was not kept")
	}
	if u, err = s.UndoChange(c.ID); err != nil || u.Heard != 2 || u.Left != 0 {
		t.Errorf("undo: %+v %v", u, err)
	}
	if f, _ := s.Feeder(); f["wren"].Answer != "" {
		t.Error("the undo left never")
	}

	// Yes for a species heard: it counts, and after the undo it waits again.
	if c, err = s.ApplyChange(Op{Kind: OpYes, From: "wren"}); err != nil {
		t.Fatal(err)
	}
	if cn := counted(t, s); cn["wren"] != 2 {
		t.Errorf("counted: %v", cn)
	}
	if _, err = s.UndoChange(c.ID); err != nil {
		t.Fatal(err)
	}
	if cn := counted(t, s); len(cn) != 0 {
		t.Errorf("counted after the undo: %v", cn)
	}
	if w := waitingHeard(t, s); w["wren"] != 2 {
		t.Errorf("waiting after the undo: %v", w)
	}
}
