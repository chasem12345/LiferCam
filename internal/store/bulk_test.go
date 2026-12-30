package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/core"
)

var bulkT0 = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func refsOf(run string, ids ...string) []VisitRef {
	var out []VisitRef
	for _, id := range ids {
		out = append(out, VisitRef{run, id})
	}
	return out
}

func markText(t *testing.T, s *Store, run, id string) string {
	t.Helper()
	m, ok, err := s.MarkOf(run, id)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s:%s@%d", m.Verdict, m.Species, m.At.UnixMilli())
}

// bulkFixture is three visits: a cardinal marked right, an unnamed bird
// renamed to a jay, and a wren with no mark.
func bulkFixture(t *testing.T) (s *Store, run string, a, b, c string) {
	s = open(t)
	run = beginRun(t, s, bulkT0, "live")
	a = addVisit(t, s, run, 1, bulkT0, "card", 0.9, nil, "")
	b = addVisit(t, s, run, 2, bulkT0.Add(time.Minute), "", 0, nil, "")
	c = addVisit(t, s, run, 3, bulkT0.Add(2*time.Minute), "wren", 0.8, nil, "")
	if err := s.SetMark(run, a, VerdictRight, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMark(run, b, VerdictRenamed, "jay"); err != nil {
		t.Fatal(err)
	}
	return
}

func TestEachBulkMarkGivesBackEveryEarlierMark(t *testing.T) {
	for _, tc := range []struct {
		action, species string
		changed         int
		after           [3]string // the species each visit then counts for
	}{
		{BulkRight, "", 2, [3]string{"card", "jay", "wren"}},
		{BulkNotBird, "", 3, [3]string{"", "", ""}},
		{BulkRenamed, "titmouse", 3, [3]string{"titmouse", "titmouse", "titmouse"}},
		{BulkRenamed, "", 3, [3]string{"", "", ""}},
		{BulkClear, "", 2, [3]string{"card", "", "wren"}},
	} {
		s, run, a, b, c := bulkFixture(t)
		ids := []string{a, b, c}
		var was [3]string
		for i, id := range ids {
			was[i] = markText(t, s, run, id)
		}
		feeder, _ := s.Feeder()
		got, err := s.ApplyBulk(tc.action, tc.species, refsOf(run, a, b, c, a))
		if err != nil {
			t.Fatal(err)
		}
		if got.Visits != tc.changed || got.ID == 0 {
			t.Errorf("%s: changed %d, id %d", tc.action, got.Visits, got.ID)
		}
		for i, id := range ids {
			if e := effByID(t, s, run, id); e.Species != tc.after[i] {
				t.Errorf("%s: visit %d is %q, want %q", tc.action, i, e.Species, tc.after[i])
			}
		}
		u, err := s.UndoChange(got.ID)
		if err != nil || u.Visits != tc.changed || u.Left != 0 {
			t.Errorf("%s: undo %+v %v", tc.action, u, err)
		}
		for i, id := range ids {
			if now := markText(t, s, run, id); now != was[i] {
				t.Errorf("%s: visit %d came back as %q, was %q", tc.action, i, now, was[i])
			}
		}
		if now, _ := s.Feeder(); fmt.Sprint(now) != fmt.Sprint(feeder) {
			t.Errorf("%s: the feeder's answers %v, were %v", tc.action, now, feeder)
		}
	}
}

func TestKeepingManyAndUndoingIt(t *testing.T) {
	s, run, a, b, c := bulkFixture(t)
	if err := s.SetKept(run, a, true); err != nil {
		t.Fatal(err)
	}
	kept := func() string {
		k, err := s.Kept()
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(k[VisitRef{run, a}], k[VisitRef{run, b}], k[VisitRef{run, c}])
	}
	for _, tc := range []struct {
		action, after string
		changed       int
	}{{BulkKeep, "true true true", 2}, {BulkUnkeep, "false false false", 1}} {
		got, err := s.ApplyBulk(tc.action, "", refsOf(run, a, b, c))
		if err != nil || got.Visits != tc.changed || kept() != tc.after {
			t.Fatalf("%s: %+v %v, kept %s", tc.action, got, err, kept())
		}
		if _, err := s.UndoChange(got.ID); err != nil || kept() != "true false false" {
			t.Fatalf("%s undone: %v, kept %s", tc.action, err, kept())
		}
	}
}

func TestSayingRightToManyNeverBringsBackARuledOutSpecies(t *testing.T) {
	s, run, a, _, c := bulkFixture(t)
	if err := s.SetFeeder("wren", AnswerNever); err != nil {
		t.Fatal(err)
	}
	got, err := s.ApplyBulk(BulkRight, "", refsOf(run, a, c))
	if err != nil || got.Skipped != 1 || got.Visits != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if fe, _ := s.Feeder(); fe["wren"].Answer != AnswerNever {
		t.Errorf("the answer is now %q", fe["wren"].Answer)
	}
}

func TestABulkActionIsAllOrNothing(t *testing.T) {
	s, run, a, _, c := bulkFixture(t)
	was := markText(t, s, run, a)
	if _, err := s.ApplyBulk(BulkNotBird, "", refsOf(run, a, c, "gone")); !errors.Is(err, ErrNoVisit) {
		t.Fatalf("with a missing visit: %v", err)
	}
	if markText(t, s, run, a) != was || markText(t, s, run, c) != "" {
		t.Error("some visits were changed")
	}
	many := make([]VisitRef, MaxBulk+1)
	for i := range many {
		many[i] = VisitRef{run, fmt.Sprint(i)}
	}
	for _, refs := range [][]VisitRef{nil, many} {
		if _, err := s.ApplyBulk(BulkNotBird, "", refs); !errors.Is(err, ErrTooMany) {
			t.Errorf("%d visits: %v", len(refs), err)
		}
		if _, err := s.DeleteVisits(refs, ""); !errors.Is(err, ErrTooMany) {
			t.Errorf("deleting %d visits: %v", len(refs), err)
		}
	}
	if _, err := s.ApplyBulk("burn", "", refsOf(run, a)); !errors.Is(err, ErrBadInput) {
		t.Errorf("an unknown action: %v", err)
	}
}

func files(t *testing.T, s *Store) int {
	t.Helper()
	n := 0
	filepath.WalkDir(s.MediaDir(), func(_ string, d os.DirEntry, err error) error { //nolint:errcheck
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestDeletingAVisitTakesItsPicturesClipAndRows(t *testing.T) {
	s, run, a, b, c := bulkFixture(t)
	replay := beginRun(t, s, bulkT0.Add(time.Hour), "replay")
	r := addVisit(t, s, replay, 1, bulkT0, "card", 0.9, nil, "")
	addClip(t, s, run, a, 100)
	before := files(t, s) // two pictures a visit, and the clip
	got, err := s.DeleteVisits(refsOf(run, a, b), "")
	if err != nil || got.Visits != 2 || got.Files != 5 {
		t.Fatalf("%+v %v", got, err)
	}
	if now := files(t, s); now != before-5 {
		t.Errorf("%d files left of %d", now, before)
	}
	n, err := s.Counts(run)
	if err != nil || n != (Counts{Visits: 1, Tracks: 1, Loose: 0, Shots: 2}) {
		t.Errorf("the run holds %+v %v", n, err)
	}
	if _, ok, _ := s.EffVisitByID(run, a); ok {
		t.Error("the visit is still there")
	}
	if markText(t, s, run, a) != "" || markText(t, s, run, b) != "" {
		t.Error("a mark is left")
	}
	// The same ids in another run are another visit.
	if n, err := s.Counts(replay); err != nil || n.Visits != 1 || n.Shots != 2 {
		t.Errorf("the replay holds %+v %v", n, err)
	}
	effByID(t, s, replay, r)
	effByID(t, s, run, c)
	if _, err := s.DeleteVisits(refsOf(run, a), ""); !errors.Is(err, ErrNoVisit) {
		t.Errorf("deleting it again: %v", err)
	}
}

func TestAVisitKeptForGoodOrStillGoingOnIsNotDeleted(t *testing.T) {
	s, run, a, _, c := bulkFixture(t)
	if err := s.SetKept(run, c, true); err != nil {
		t.Fatal(err)
	}
	before := files(t, s)
	var no NoDeleteError
	if _, err := s.DeleteVisits(refsOf(run, a, c), ""); !errors.As(err, &no) || no.Kept != 1 {
		t.Fatalf("with a kept visit: %v", err)
	}
	tr := track(9, "feeder", bulkT0.Add(time.Hour), time.Second, "card", 0.9)
	if err := s.SaveTrack(run, tr, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVisit(run, core.Visit{ID: "open", Camera: "feeder", Start: tr.Start, End: tr.End, Tracks: []int64{9}, Best: tr.Shots[0]}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteVisits(refsOf(run, a, "open"), run); !errors.As(err, &no) || no.Open != 1 {
		t.Fatalf("with an open visit: %v", err)
	}
	if files(t, s) != before+2 {
		t.Error("a refused delete removed files")
	}
	effByID(t, s, run, a)
	// Left open by a run that has ended, it can go.
	if _, err := s.DeleteVisits(refsOf(run, "open"), ""); err != nil {
		t.Errorf("a cut off run's open visit: %v", err)
	}
}

func TestAPathOutOfThePictureFolderStopsTheDelete(t *testing.T) {
	s, run, a, _, c := bulkFixture(t)
	if _, err := s.db.Exec(`UPDATE visits SET best_file='../lifercam.db' WHERE id=?`, c); err != nil {
		t.Fatal(err)
	}
	before := files(t, s)
	if _, err := s.DeleteVisits(refsOf(run, a, c), ""); err == nil {
		t.Fatal("deleted anyway")
	}
	if files(t, s) != before {
		t.Error("files were removed")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "lifercam.db")); err != nil {
		t.Error("the database is gone")
	}
}

func TestAnUndoAfterADeleteLeavesNoMarkBehind(t *testing.T) {
	s, run, a, _, c := bulkFixture(t)
	got, err := s.ApplyBulk(BulkClear, "", refsOf(run, a))
	if err != nil {
		t.Fatal(err)
	}
	more, err := s.ApplyBulk(BulkNotBird, "", refsOf(run, c))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteVisits(refsOf(run, a, c), ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{got.ID, more.ID} {
		u, err := s.UndoChange(id)
		if err != nil || u.Visits != 0 || u.Left != 1 {
			t.Errorf("undo %d: %+v %v", id, u, err)
		}
	}
	if markText(t, s, run, a) != "" {
		t.Error("a mark came back for a deleted visit")
	}
}

func TestAVisitsAreaIsStoredAndRead(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, bulkT0, "live")
	tr := track(1, "feeder", bulkT0, time.Second, "card", 0.9)
	if err := s.SaveTrack(run, tr, ""); err != nil {
		t.Fatal(err)
	}
	v := core.Visit{ID: "v", Camera: "feeder", Species: "card", Start: tr.Start, End: tr.End, Tracks: []int64{1}, Best: tr.Shots[0], Area: "Bath"}
	if err := s.SaveVisit(run, v, false); err != nil {
		t.Fatal(err)
	}
	if e := effByID(t, s, run, "v"); e.Area != "Bath" {
		t.Errorf("area %q", e.Area)
	}
	v.Area = "Feeder"
	if err := s.SaveVisit(run, v, true); err != nil {
		t.Fatal(err)
	}
	row, _, _, err := s.Visit(run, "v")
	if err != nil || row.Area != "Feeder" {
		t.Errorf("area %q %v", row.Area, err)
	}
}
