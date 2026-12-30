package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"lifercam/internal/core"
)

// labelStore has six closed live visits, three whose name is unsure and three
// whose name is not, and a replay's visit that is never drawn.
func labelStore(t *testing.T) (s *Store, run string, unsure, sure []string) {
	t.Helper()
	s = open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run = beginRun(t, s, t0, "live")
	n := int64(0)
	add := func(species string, p float64) string {
		n++
		return addVisit(t, s, run, n, t0.Add(time.Duration(n)*time.Minute), species, p, nil, "")
	}
	unsure = []string{add("", 0), add("card", 0.89), add("wren", 0.5)}
	sure = []string{add("card", 0.9), add("card", 0.99), add("jay", 0.95)}
	replay := beginRun(t, s, t0.Add(time.Hour), "replay")
	addVisit(t, s, replay, 20, t0.Add(time.Hour), "", 0, nil, "")
	return s, run, unsure, sure
}

func next(t *testing.T, s *Store) (VisitRef, bool) {
	t.Helper()
	ref, ok, err := s.NextToLabel(VisitRef{})
	if err != nil {
		t.Fatal(err)
	}
	return ref, ok
}

func TestTheLabelSampleDrawsFromBothHalvesAndNeverRepeats(t *testing.T) {
	s, run, unsure, sure := labelStore(t)
	is := map[string]bool{}
	for _, id := range unsure {
		is[id] = true
	}
	seen := map[VisitRef]bool{}
	var order []bool
	for {
		ref, ok := next(t, s)
		if !ok {
			break
		}
		if again, _ := next(t, s); again != ref {
			t.Fatalf("loading again drew %v, then %v", ref, again)
		}
		if ref.Run != run || seen[ref] {
			t.Fatalf("drew %v again or from a replay", ref)
		}
		seen[ref] = true
		order = append(order, is[ref.ID])
		if err := s.LabelVisit(ref.Run, ref.ID, VerdictUnclear, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != len(unsure)+len(sure) {
		t.Fatalf("drew %d visits", len(seen))
	}
	for i, u := range order {
		if u != (i%2 == 0) {
			t.Fatalf("the halves did not take turns: %v", order)
		}
	}
}

func TestAMarkedOrOpenVisitIsNotDrawn(t *testing.T) {
	s, run, unsure, sure := labelStore(t)
	for i, id := range append(unsure[1:], sure...) {
		verdict := []string{VerdictNotBird, VerdictRenamed, VerdictUnclear}[i%3]
		if err := s.SetMark(run, id, verdict, ""); err != nil {
			t.Fatal(err)
		}
	}
	ref, ok := next(t, s)
	if !ok || ref.ID != unsure[0] {
		t.Fatalf("drew %v %v, want only %s", ref, ok, unsure[0])
	}
	// A preferred visit that may not be drawn is passed over.
	if got, _, err := s.NextToLabel(VisitRef{run, sure[0]}); err != nil || got != ref {
		t.Fatalf("a marked visit was drawn: %v %v", got, err)
	}
	tr := track(30, "feeder", time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC), time.Second, "", 0)
	if err := s.SaveTrack(run, tr, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVisit(run, core.Visit{ID: "open", Camera: "feeder", Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{30}, Best: tr.Shots[0]}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.LabelVisit(run, ref.ID, VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if got, ok := next(t, s); ok {
		t.Fatalf("an open visit was drawn: %v", got)
	}
}

func TestAnUnclearMarkChangesNothing(t *testing.T) {
	s, run, unsure, sure := labelStore(t)
	if err := s.SetFeeder("card", AnswerNever); err != nil {
		t.Fatal(err)
	}
	before, err := s.EffVisits("", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	fe, _ := s.Feeder()
	waiting, err := s.WaitingNamed(3)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range append(append([]string{}, unsure...), sure...) {
		if err := s.LabelVisit(run, id, VerdictUnclear, ""); err != nil {
			t.Fatal(err)
		}
	}
	after, err := s.EffVisits("", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range after {
		b := before[i]
		if a.Species != b.Species || a.Counted != b.Counted || a.Waiting != b.Waiting || a.NotBird != b.NotBird || a.RuledOut != b.RuledOut {
			t.Errorf("%s changed: %+v, was %+v", a.ID, a, b)
		}
	}
	if now, _ := s.Feeder(); len(now) != len(fe) {
		t.Errorf("feeder answers changed: %v", now)
	}
	got, err := s.WaitingNamed(3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(waiting) || got[0].Species != waiting[0].Species || got[0].Visits != waiting[0].Visits {
		t.Errorf("waiting on Check changed: %+v, was %+v", got, waiting)
	}
}

func TestAnAnswerOnCheckWritesOverAnUnclearMarkAndUndoPutsItBack(t *testing.T) {
	s, run, _, sure := labelStore(t)
	jay := sure[2]
	if err := s.LabelVisit(run, jay, VerdictUnclear, ""); err != nil {
		t.Fatal(err)
	}
	c, err := s.ApplyChange(Op{Kind: OpNamed, From: "jay", To: "wren"})
	if err != nil {
		t.Fatal(err)
	}
	if e := effByID(t, s, run, jay); c.Visits != 1 || e.Species != "wren" {
		t.Fatalf("the Check answer: %+v %+v", c, e)
	}
	if _, err := s.UndoChange(c.ID); err != nil {
		t.Fatal(err)
	}
	if m, ok, _ := s.MarkOf(run, jay); !ok || m.Verdict != VerdictUnclear {
		t.Fatalf("after undo: %+v %v", m, ok)
	}
}

func TestLabellingWritesTheMarkAndUndoTakesItBack(t *testing.T) {
	s, run, unsure, sure := labelStore(t)
	card := sure[0]
	if err := s.LabelVisit(run, unsure[0], VerdictRight, ""); !errors.Is(err, ErrBadInput) {
		t.Fatalf("right with no name: %v", err)
	}
	if err := s.LabelVisit(run, "nope", VerdictNotBird, ""); !errors.Is(err, ErrNoVisit) {
		t.Fatalf("no visit: %v", err)
	}
	if err := s.LabelVisit(run, card, VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.LabelVisit(run, card, VerdictNotBird, ""); !errors.Is(err, ErrLabelled) {
		t.Fatalf("answered twice: %v", err)
	}
	if fe, _ := s.Feeder(); fe["card"].Answer != AnswerYes {
		t.Fatalf("no yes for card: %v", fe)
	}
	if err := s.SkipLabel(run, unsure[0]); err != nil {
		t.Fatal(err)
	}
	tally, err := s.LabelCounts(time.Time{})
	if err != nil || tally.Total != 1 || tally.Today != 1 || tally.Skipped != 1 || tally.ByVerdict[VerdictRight] != 1 {
		t.Fatalf("tally: %+v %v", tally, err)
	}
	// The skip goes first, then the answer and its yes.
	for _, want := range []string{unsure[0], card} {
		ref, ok, err := s.UndoLabel()
		if err != nil || !ok || ref.ID != want {
			t.Fatalf("undo: %v %v %v, want %s", ref, ok, err, want)
		}
	}
	if _, ok, _ := s.MarkOf(run, card); ok {
		t.Error("the mark is still there")
	}
	if fe, _ := s.Feeder(); len(fe) != 0 {
		t.Errorf("the yes is still there: %v", fe)
	}
	if _, ok, err := s.UndoLabel(); ok || err != nil {
		t.Errorf("undo with nothing: %v %v", ok, err)
	}
}

func TestSkippedVisitsComeBackOnRequest(t *testing.T) {
	s, _, _, _ := labelStore(t)
	n := 0
	for ref, ok := next(t, s); ok; ref, ok = next(t, s) {
		if err := s.SkipLabel(ref.Run, ref.ID); err != nil {
			t.Fatal(err)
		}
		if n++; n > 6 {
			t.Fatal("a skipped visit was drawn again")
		}
	}
	if err := s.UnskipLabels(); err != nil {
		t.Fatal(err)
	}
	if _, ok := next(t, s); !ok {
		t.Fatal("nothing to draw after unskipping")
	}
}

func TestEveryMarkIsListedWithWhereItCameFrom(t *testing.T) {
	s, run, unsure, sure := labelStore(t)
	at := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now = func() time.Time { at = at.Add(time.Second); return at }
	defer func() { now = time.Now }()
	for _, err := range []error{
		s.LabelVisit(run, unsure[0], VerdictNotBird, ""),
		s.LabelVisit(run, sure[0], VerdictUnclear, ""),
		s.SetMark(run, sure[0], VerdictRenamed, "jay"),
		s.SetMark(run, sure[1], VerdictRight, ""),
		s.Close(),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	ro, err := OpenReadOnly(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.SetMark(run, sure[2], VerdictRight, ""); err == nil {
		t.Fatal("a read-only store took a mark")
	}
	got, err := ro.Labels()
	if err != nil {
		t.Fatal(err)
	}
	want := [][3]string{{unsure[0], FromLabelPage, "unsure"}, {sure[0], FromChanged, "sure"}, {sure[1], FromElsewhere, ""}}
	if len(got) != len(want) {
		t.Fatalf("labels: %+v", got)
	}
	for i, l := range got {
		if [3]string{l.ID, l.From, l.Drawn} != want[i] {
			t.Errorf("label %d: %s %s %q, want %v", i, l.ID, l.From, l.Drawn, want[i])
		}
		if len(l.Pictures) == 0 {
			t.Fatalf("label %d has no pictures", i)
		}
		if _, err := os.Stat(l.Pictures[0]); err != nil {
			t.Errorf("label %d: %v", i, err)
		}
	}
	if _, err := OpenReadOnly(t.TempDir()); err == nil {
		t.Error("opened a folder with no database")
	}
}
