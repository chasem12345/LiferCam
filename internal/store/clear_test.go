package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/core"
)

var clearT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// pictures are the files a track still has rows for.
func pictures(t *testing.T, s *Store, run string, id int64) []string {
	t.Helper()
	tracks, err := s.tracksWhere(`run=? AND id=?`, run, id)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("track %d: %v %v", id, tracks, err)
	}
	var out []string
	for _, sh := range tracks[0].Shots {
		if _, err := os.Stat(filepath.Join(s.MediaDir(), sh.File)); err != nil {
			t.Errorf("track %d has a row for a picture that is not there: %v", id, err)
		}
		out = append(out, sh.File)
	}
	return out
}

func clearBefore(t *testing.T, s *Store, before time.Time) Cleared {
	t.Helper()
	c, err := s.ClearOldPictures(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestOldExtraPicturesAreClearedAndTheBestIsKept(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	addVisit(t, s, run, 3, clearT0.Add(-time.Hour), "card", 0.9, nil, "") // the first one keeps everything
	v := addVisit(t, s, run, 1, clearT0, "card", 0.9, nil, "")
	if err := s.SetFeeder("card", AnswerYes); err != nil {
		t.Fatal(err)
	}
	addVisit(t, s, run, 2, clearT0.AddDate(0, 0, 10), "card", 0.9, nil, "") // young
	before := pictures(t, s, run, 1)
	extra := filepath.Join(s.MediaDir(), before[1])
	st, err := os.Stat(extra)
	if err != nil {
		t.Fatal(err)
	}

	c := clearBefore(t, s, clearT0.AddDate(0, 0, 5))
	if c.Pictures != 1 || c.Bytes != st.Size() {
		t.Errorf("cleared %+v, want 1 picture of %d bytes", c, st.Size())
	}
	left := pictures(t, s, run, 1)
	if len(left) != 1 || left[0] != effByID(t, s, run, v).BestFile || exists(extra) {
		t.Errorf("left %v", left)
	}
	if got := pictures(t, s, run, 2); len(got) != 2 {
		t.Errorf("young pictures were cleared: %v", got)
	}
	if n, _ := s.Counts(run); n.Tracks != 3 || n.Visits != 3 {
		t.Errorf("tracks or visits were deleted: %+v", n)
	}
	if c = clearBefore(t, s, clearT0.AddDate(0, 0, 5)); c.Pictures != 0 {
		t.Errorf("a second pass cleared %+v", c)
	}
}

func TestPicturesOfAnOpenOrUnansweredVisitAreKept(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	rep := beginRun(t, s, clearT0.Add(time.Hour), "replay")
	rare := []core.Candidate{{ID: "rare", P: 0.6}}
	held := []core.Candidate{{ID: "card", P: 0.6}}
	at := func(n int) time.Time { return clearT0.Add(time.Duration(n) * time.Minute) }

	addVisit(t, s, run, 1, at(1), "wren", 0.9, nil, "")                   // new to the feeder: its card shows best pictures
	addVisit(t, s, run, 2, at(2), "", 0, rare, "never recorded in US-OK") // waits for a yes
	addVisit(t, s, run, 3, at(3), "", 0, held, "")                        // unnamed: no card asks
	marked := addVisit(t, s, run, 4, at(4), "wren", 0.9, nil, "")
	open := addVisit(t, s, run, 5, at(5), "card", 0.9, nil, "")
	addVisit(t, s, run, 6, at(6), "card", 0.9, nil, "") // card has a yes
	addVisit(t, s, rep, 7, at(7), "card", 0.9, nil, "") // a replay is never cleared
	cutOff := addVisit(t, s, run, 9, at(9), "card", 0.9, nil, "")
	// The first and newest of each species keep everything: put others at both ends.
	for i, sp := range []string{"card", "wren", "rare"} {
		addVisit(t, s, run, int64(10+i), at(0), sp, 0.9, nil, "")
		addVisit(t, s, run, int64(13+i), at(30), sp, 0.9, nil, "")
	}
	if err := s.SaveTrack(run, track(8, "feeder", at(8), time.Second, "", 0), "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMark(run, marked, VerdictNotBird, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFeeder("card", AnswerYes); err != nil {
		t.Fatal(err)
	}
	// An open visit is still going on; one left open by a run that was cut off
	// days ago is not.
	if _, err := s.db.Exec(`UPDATE visits SET closed=0, end_ms=? WHERE id=?`, ms(clearT0.AddDate(0, 0, 2)), open); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE visits SET closed=0 WHERE id=?`, cutOff); err != nil {
		t.Fatal(err)
	}

	check := func(when string, want map[int64]int) {
		t.Helper()
		clearBefore(t, s, clearT0.AddDate(0, 0, 1))
		for id, n := range want {
			r := run
			if id == 7 {
				r = rep
			}
			if got := pictures(t, s, r, id); len(got) != n {
				t.Errorf("%s: track %d has %d pictures, want %d", when, id, len(got), n)
			}
		}
	}
	check("unanswered", map[int64]int{1: 1, 2: 2, 3: 1, 4: 1, 5: 2, 6: 1, 7: 2, 8: 0, 9: 1})

	// Ruling out the first guess hides the card, but that can be taken back.
	if err := s.SetFeeder("rare", AnswerNever); err != nil {
		t.Fatal(err)
	}
	check("ruled out", map[int64]int{2: 2})

	// Once answered, only the best pictures stay.
	if err := s.SetFeeder("wren", AnswerYes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameWaiting("rare", "rare"); err != nil {
		t.Fatal(err)
	}
	check("answered", map[int64]int{1: 1, 2: 1, 5: 2})
}

func TestAPictureAlreadyGoneCountsAsClearedAndEmptyFoldersGo(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	// More than one batch, in no visit, so every picture goes.
	n := int64(clearBatch/2 + 5)
	for id := int64(1); id <= n; id++ {
		if err := s.SaveTrack(run, track(id, "feeder", clearT0, time.Second, "", 0), "ignored"); err != nil {
			t.Fatal(err)
		}
	}
	gone := pictures(t, s, run, 1)[0]
	if err := os.Remove(filepath.Join(s.MediaDir(), gone)); err != nil {
		t.Fatal(err)
	}
	if c := clearBefore(t, s, clearT0.AddDate(0, 0, 1)); c.Pictures != int(n)*2 {
		t.Errorf("cleared %d pictures, want %d", c.Pictures, n*2)
	}
	if c, _ := s.Counts(run); c.Shots != 0 || c.Tracks != int(n) {
		t.Errorf("counts %+v", c)
	}
	left, err := os.ReadDir(s.MediaDir())
	if err != nil || len(left) != 0 {
		t.Errorf("the picture folder: %v %v; want it there and empty", left, err)
	}
	// A new picture can be saved where a folder was removed.
	if err := s.SaveTrack(run, track(n+1, "feeder", clearT0, time.Second, "", 0), ""); err != nil {
		t.Fatal(err)
	}
}

func TestNothingOutsideThePictureFolderIsTouched(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.jpg")
	beside := filepath.Join(s.dir, "beside.jpg") // next to the media folder
	for _, p := range []string{victim, beside} {
		if err := os.WriteFile(p, []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bad := []string{victim, "../beside.jpg", "a/../../beside.jpg", `..\beside.jpg`, "", "."}
	if err := os.Symlink(outside, filepath.Join(s.MediaDir(), "link")); err == nil {
		bad = append(bad, "link/victim.jpg")
	}
	for i, file := range bad {
		if _, err := s.db.Exec(`INSERT INTO shots (run, camera, track_id, n, time_ms, file) VALUES (?,?,?,?,?,?)`,
			run, "feeder", 1, i, ms(clearT0), file); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.ClearOldPictures(context.Background(), clearT0.AddDate(0, 0, 1))
	if err == nil || c.Pictures != 0 {
		t.Errorf("cleared %+v, err %v", c, err)
	}
	if !exists(victim) || !exists(beside) || !exists(s.MediaDir()) {
		t.Error("something outside the picture folder was deleted")
	}
	if n, _ := s.Counts(run); n.Shots != len(bad) {
		t.Errorf("%d rows left, want %d", n.Shots, len(bad))
	}
}

func TestClearingStopsWhenAskedTo(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	if err := s.SaveTrack(run, track(1, "feeder", clearT0, time.Second, "", 0), "ignored"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if c, err := s.ClearOldPictures(ctx, clearT0.AddDate(0, 0, 1)); !errors.Is(err, context.Canceled) || c.Pictures != 0 {
		t.Errorf("cleared %+v, err %v", c, err)
	}
}
