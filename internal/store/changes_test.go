package store

import (
	"errors"
	"testing"
	"time"

	"lifercam/internal/core"
)

// changeStore holds one live run with two visits named tit and one named jay.
func changeStore(t *testing.T) (*Store, string) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := NewRunID(t0, "live")
	if err := s.BeginRun(Run{ID: run, Started: t0, Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	for i, v := range []struct{ id, species string }{{"v1", "tit"}, {"v2", "tit"}, {"v3", "jay"}} {
		at := t0.Add(time.Duration(i) * time.Minute)
		if err := s.SaveVisit(run, core.Visit{ID: v.id, Camera: "feeder", Species: v.species, P: 0.9, Start: at, End: at, Count: 1}, true); err != nil {
			t.Fatal(err)
		}
	}
	return s, run
}

func TestUndoPutsBackOnlyWhatTheAnswerChanged(t *testing.T) {
	s, run := changeStore(t)
	// The owner had said yes to the warbler before; the undo keeps that answer.
	if err := s.SetFeeder("warbler", AnswerYes); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMark(run, "v3", VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Feeder()
	c, err := s.ApplyChange(Op{Kind: OpNamed, From: "tit", To: "warbler", Never: true})
	if err != nil || c.Visits != 2 {
		t.Fatalf("apply: %+v %v", c, err)
	}
	if fe, _ := s.Feeder(); fe["tit"].Answer != AnswerNever {
		t.Fatalf("never not set: %+v", fe)
	}
	got, ok, err := s.ChangeByID(c.ID)
	if err != nil || !ok || got.Visits != 2 || got.Op != c.Op {
		t.Fatalf("by id: %+v %v %v", got, ok, err)
	}
	u, err := s.UndoChange(c.ID)
	if err != nil || u != (Undone{Visits: 2}) {
		t.Fatalf("undo: %+v %v", u, err)
	}
	for _, id := range []string{"v1", "v2"} {
		if _, marked, _ := s.MarkOf(run, id); marked {
			t.Errorf("%s is still marked", id)
		}
	}
	if m, marked, _ := s.MarkOf(run, "v3"); !marked || m.Verdict != VerdictNotBird {
		t.Errorf("another mark was touched: %+v %v", m, marked)
	}
	after, _ := s.Feeder()
	if len(after) != len(before) || after["warbler"] != before["warbler"] {
		t.Errorf("feeder %+v, want %+v", after, before)
	}
	if _, err := s.UndoChange(c.ID); !errors.Is(err, ErrNoChange) {
		t.Errorf("a second undo: %v", err)
	}
}

func TestUndoLeavesWhatWasChangedSince(t *testing.T) {
	s, run := changeStore(t)
	c, err := s.ApplyChange(Op{Kind: OpNamed, From: "tit", To: "warbler", Never: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMark(run, "v1", VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearFeeder("tit"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UndoChange(c.ID)
	if err != nil || u != (Undone{Visits: 1, Left: 2}) {
		t.Fatalf("undo: %+v %v", u, err)
	}
	if m, marked, _ := s.MarkOf(run, "v1"); !marked || m.Verdict != VerdictNotBird {
		t.Errorf("the newer mark was lost: %+v %v", m, marked)
	}
	if fe, _ := s.Feeder(); len(fe) != 0 {
		t.Errorf("feeder: %+v", fe)
	}
}

func TestOnlyTheNewestChangesAreKept(t *testing.T) {
	s, _ := changeStore(t)
	first, err := s.ApplyChange(Op{Kind: OpYes, From: "jay"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < changesKept; i++ {
		if _, err := s.ApplyChange(Op{Kind: OpYes, From: "jay"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := s.ChangeByID(first.ID); ok {
		t.Error("the oldest change is still there")
	}
	if _, err := s.ApplyChange(Op{Kind: "odd", From: "jay"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("an invented kind: %v", err)
	}
}
