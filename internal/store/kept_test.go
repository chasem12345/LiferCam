package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/core"
)

func day(n int) time.Time { return clearT0.AddDate(0, 0, n) }

// left is how many pictures each of a run's tracks still has.
func left(t *testing.T, s *Store, when, run string, want map[int64]int) {
	t.Helper()
	for id, n := range want {
		if got := pictures(t, s, run, id); len(got) != n {
			t.Errorf("%s: track %d has %d pictures, want %d", when, id, len(got), n)
		}
	}
}

// clipsLeft says which visits still have their clip, on disk too.
func clipsLeft(t *testing.T, s *Store, when, run string, ids []string, want ...bool) {
	t.Helper()
	for i, id := range ids {
		f := clipOf(t, s, run, id).ClipFile
		if has := f != "" && exists(filepath.Join(s.MediaDir(), f)); has != want[i] {
			t.Errorf("%s: visit %d has a clip %v, want %v", when, i+1, has, want[i])
		}
	}
}

func yes(t *testing.T, s *Store, species ...string) {
	t.Helper()
	for _, sp := range species {
		if err := s.SetFeeder(sp, AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
}

func keep(t *testing.T, s *Store, run, id string, on bool) {
	t.Helper()
	if err := s.SetKept(run, id, on); err != nil {
		t.Fatal(err)
	}
}

func clearUnnamed(t *testing.T, s *Store, before time.Time) ClearedUnnamed {
	t.Helper()
	c, err := s.ClearUnnamed(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// cardVisits makes n counted visits of one species a day apart, each with a
// clip of 1000 bytes. Visit i (from 1) has track i.
func cardVisits(t *testing.T, s *Store, run string, n int) []string {
	t.Helper()
	yes(t, s, "card")
	var ids []string
	for i := 1; i <= n; i++ {
		id := addVisit(t, s, run, int64(i), day(i), "card", 0.9, nil, "")
		addClip(t, s, run, id, 1000)
		ids = append(ids, id)
	}
	return ids
}

func TestAKeptVisitLosesNoPictureAndNotItsClip(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	ids := cardVisits(t, s, run, 5)
	keep(t, s, run, ids[2], true)
	keep(t, s, run, ids[2], true)                        // twice is once
	addVisit(t, s, run, 3, day(3), "card", 0.9, nil, "") // saved again
	if k, err := s.Kept(); err != nil || len(k) != 1 || !k[VisitRef{run, ids[2]}] {
		t.Fatalf("kept %v %v", k, err)
	}
	clearBefore(t, s, day(30))
	left(t, s, "kept", run, map[int64]int{2: 1, 3: 2, 4: 1})
	clearClips(t, s, day(30), 1)
	clipsLeft(t, s, "kept", run, ids, true, false, true, false, true)

	keep(t, s, run, ids[2], false)
	clearBefore(t, s, day(30))
	left(t, s, "no longer kept", run, map[int64]int{3: 1})
	clearClips(t, s, day(30), 0)
	clipsLeft(t, s, "no longer kept", run, ids, true, false, false, false, true)

	if err := s.SetKept(run, "no-such-visit", true); err != ErrNoVisit {
		t.Errorf("keeping no visit: %v", err)
	}
}

func TestAKeptVisitJoinedIntoAnotherStaysKept(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	a, b := track(1, "feeder", day(0), time.Second, "card", 0.9), track(2, "feeder", day(0).Add(time.Minute), time.Second, "card", 0.9)
	for id, tr := range map[string]core.Track{"A": a, "B": b} {
		if err := s.SaveTrack(run, tr, ""); err != nil {
			t.Fatal(err)
		}
		v := core.Visit{ID: id, Camera: "feeder", Species: "card", Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{tr.ID}, Best: tr.Shots[0]}
		if err := s.SaveVisit(run, v, false); err != nil {
			t.Fatal(err)
		}
	}
	keep(t, s, run, "B", true)
	v := core.Visit{ID: "A", Camera: "feeder", Species: "card", Start: a.Start, End: b.End, Count: 1, Tracks: []int64{1, 2}, Best: a.Shots[0]}
	if err := s.SaveVisit(run, v, true); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.Kept(); !k[VisitRef{run, "A"}] {
		t.Errorf("kept after joining: %v", k)
	}
}

func TestTheFirstAndNewestVisitOfEachSpeciesAreKept(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	ids := cardVisits(t, s, run, 3)
	yes(t, s, "wren")
	addVisit(t, s, run, 10, day(2), "wren", 0.9, nil, "") // the only wren: first and newest

	clearBefore(t, s, day(30))
	left(t, s, "three cardinals", run, map[int64]int{1: 2, 2: 1, 3: 2, 10: 2})
	c := clearClips(t, s, day(30), 0)
	if c.Old != 1 {
		t.Errorf("cleared %+v", c)
	}
	clipsLeft(t, s, "three cardinals", run, ids, true, false, true)

	// A newer cardinal: the third is clearable again.
	id := addVisit(t, s, run, 4, day(4), "card", 0.9, nil, "")
	addClip(t, s, run, id, 1000)
	clearBefore(t, s, day(30))
	left(t, s, "a newer one", run, map[int64]int{1: 2, 3: 1, 4: 2})
	clearClips(t, s, day(30), 0)
	clipsLeft(t, s, "a newer one", run, append(ids, id), true, false, false, true)
}

func TestMarksChangeWhichVisitIsFirstOrNewest(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	ids := cardVisits(t, s, run, 5)
	ref := func(n int) VisitRef { return VisitRef{run, ids[n-1]} }
	ends := func(when string, want ...VisitRef) {
		t.Helper()
		got, err := s.firstAndNewest()
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("%s: %v lacks %v", when, got, w)
			}
		}
	}
	mark := func(n int, verdict, species string) {
		t.Helper()
		if err := s.SetMark(run, ids[n-1], verdict, species); err != nil {
			t.Fatal(err)
		}
	}
	ends("unmarked", ref(1), ref(5))
	mark(1, VerdictNotBird, "")
	ends("the first is not a bird", ref(2), ref(5))
	mark(5, VerdictRenamed, "jay")
	ends("the newest is a jay", ref(2), ref(4), ref(5))
	mark(3, VerdictRenamed, "jay")
	ends("two jays", ref(2), ref(4), ref(3), ref(5))
	mark(4, VerdictRenamed, "")
	ends("one not known", ref(2), ref(3), ref(5))

	// Without a yes only the marked visits count.
	mark(2, VerdictRight, "")
	if err := s.ClearFeeder("card"); err != nil {
		t.Fatal(err)
	}
	addVisit(t, s, run, 7, day(7), "card", 0.9, nil, "")
	ends("no yes", ref(2), ref(3), ref(5))
	if err := s.SetFeeder("card", AnswerNever); err != nil {
		t.Fatal(err)
	}
	ends("never", ref(2), ref(3), ref(5))

	clearBefore(t, s, day(30))
	left(t, s, "after the marks", run, map[int64]int{1: 1, 2: 2, 3: 2, 4: 1, 5: 2, 7: 1})
}

func TestKeptClipsCountTowardTheRoomButAreNeverRemoved(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	ids := cardVisits(t, s, run, 5) // the first and the fifth are protected

	// Room for three: the two protected ones count, so one other may stay.
	c := clearClips(t, s, time.Time{}, 3000)
	if c != (ClearedClips{Over: 2, OverBytes: 2000}) {
		t.Errorf("room for three: %+v", c)
	}
	clipsLeft(t, s, "room for three", run, ids, true, false, false, true, true)

	// The protected ones alone are over: every other clip goes, and it is said.
	c = clearClips(t, s, time.Time{}, 1500)
	if c != (ClearedClips{Over: 1, OverBytes: 1000, KeptOver: true}) {
		t.Errorf("room for one: %+v", c)
	}
	clipsLeft(t, s, "room for one", run, ids, true, false, false, false, true)
	if n, _ := s.ClipBytes(); n != 2000 {
		t.Errorf("clips take %d", n)
	}
	// And again with nothing left to remove.
	if c = clearClips(t, s, day(30), 1500); c != (ClearedClips{KeptOver: true}) {
		t.Errorf("a second pass: %+v", c)
	}
	if c = clearClips(t, s, time.Time{}, 2000); c != (ClearedClips{}) {
		t.Errorf("just room: %+v", c)
	}
}

func TestOldPicturesAndClipsOfBirdsThatWereNotNamedAreCleared(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	rare := []core.Candidate{{ID: "rare", P: 0.6}}
	var ids []string
	add := func(n int64, at time.Time, species, note string, cands []core.Candidate) string {
		id := addVisit(t, s, run, n, at, species, 0.9, cands, note)
		addClip(t, s, run, id, 1000)
		ids = append(ids, id)
		return id
	}
	add(1, day(1), "", "", nil)                         // goes
	add(2, day(2), "card", "", nil)                     // named
	add(3, day(3), "", "never recorded in US-OK", rare) // waits on Check
	kept := add(4, day(4), "", "", nil)                 // kept for good
	marked := add(5, day(5), "", "", nil)               // marked
	open := add(6, day(6), "", "", nil)                 // still going on
	add(7, day(20), "", "", nil)                        // young
	add(8, day(8), "wren", "", nil)                     // named, waiting for a yes
	if err := s.SaveTrack(run, track(9, "feeder", day(9), time.Second, "", 0), "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTrack(run, track(10, "feeder", day(20), time.Second, "", 0), "ignored"); err != nil {
		t.Fatal(err)
	}
	keep(t, s, run, kept, true)
	if err := s.SetMark(run, marked, VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE visits SET closed=0, end_ms=? WHERE id=?`, ms(day(15)), open); err != nil {
		t.Fatal(err)
	}
	best := clipOf(t, s, run, ids[0]).BestFile

	c := clearUnnamed(t, s, day(10))
	if c.Pictures != 4 || c.Clips != 1 || c.ClipBytes != 1000 || c.Bytes == 0 {
		t.Errorf("cleared %+v", c)
	}
	left(t, s, "unnamed rule", run, map[int64]int{1: 0, 2: 2, 3: 2, 4: 2, 5: 2, 6: 2, 7: 2, 8: 2, 9: 0, 10: 2})
	clipsLeft(t, s, "unnamed rule", run, ids, false, true, true, true, true, true, true, true)
	if v := clipOf(t, s, run, ids[0]); v.BestFile != "" || exists(filepath.Join(s.MediaDir(), best)) {
		t.Errorf("the best picture: %+v", v)
	}
	if n, _ := s.Counts(run); n.Visits != 8 || n.Tracks != 10 {
		t.Errorf("tracks or visits were deleted: %+v", n)
	}
	if c = clearUnnamed(t, s, day(10)); c != (ClearedUnnamed{}) {
		t.Errorf("a second pass: %+v", c)
	}
}

func TestClearingLeavesReplayRunsAlone(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "replay")
	ids := cardVisits(t, s, run, 3)
	u := addVisit(t, s, run, 4, day(4), "", 0, nil, "")
	addClip(t, s, run, u, 1000)
	if err := s.SaveTrack(run, track(5, "feeder", day(5), time.Second, "", 0), "ignored"); err != nil {
		t.Fatal(err)
	}
	clearUnnamed(t, s, day(30))
	clearBefore(t, s, day(30))
	clearClips(t, s, day(30), 1)
	left(t, s, "replay", run, map[int64]int{1: 2, 2: 2, 3: 2, 4: 2, 5: 2})
	clipsLeft(t, s, "replay", run, append(ids, u), true, true, true, true)
	if got, err := s.firstAndNewest(); err != nil || len(got) != 0 {
		t.Errorf("a replay's visits are first or newest: %v %v", got, err)
	}
}

// BenchmarkFirstAndNewestOfAYear measures what is worked out before anything is
// deleted, on a year of made-up visits: 180,000 of 300 species, some common and
// some rare, some not named, some marked, a few species not answered.
func BenchmarkFirstAndNewestOfAYear(b *testing.B) {
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	const visits, species, runs = 180_000, 300, 400
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	must := func(query string, args ...any) {
		if _, err := tx.Exec(query, args...); err != nil {
			b.Fatal(err)
		}
	}
	for r := range runs {
		must(`INSERT INTO runs (id, started_ms, mode, source) VALUES (?,?,'live','feeder')`, fmt.Sprintf("r%03d", r), r)
	}
	for sp := range species {
		if sp%20 != 0 {
			must(`INSERT INTO feeder (species, answer, at_ms) VALUES (?,'yes',0)`, fmt.Sprintf("sp%03d", sp))
		}
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range visits {
		sp := ""
		if i%8 != 0 {
			f := rnd.Float64()
			sp = fmt.Sprintf("sp%03d", int(f*f*f*species))
		}
		run, id := fmt.Sprintf("r%03d", i*runs/visits), fmt.Sprintf("v%06d", i)
		at := ms(clearT0) + int64(i)*175_000
		must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed) VALUES (?,?,'feeder',?,0.9,?,?,1,1)`, run, id, sp, at, at+8000)
		if i%37 == 0 {
			must(`INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES (?,?,'renamed',?,0)`, run, id, fmt.Sprintf("sp%03d", i%11))
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		got, err := s.firstAndNewest()
		if err != nil || len(got) < species {
			b.Fatalf("%d found, %v", len(got), err)
		}
	}
}
