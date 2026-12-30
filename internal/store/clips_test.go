package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAnOlderDatabaseOpensAndGainsTheClipColumns(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "lifercam.db"))
	if err != nil {
		t.Fatal(err)
	}
	// The tables as they were before clips: schema has not changed.
	if _, err := db.Exec(schema + `
		INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count) VALUES ('r1', 'v1', 'feeder', 'card', 0.9, 2000, 3000, 1);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // and opens again
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		v, _, ok, err := s.Visit("r1", "v1")
		if err != nil || !ok || v.Species != "card" || v.ClipFile != "" || v.ClipBytes != 0 {
			t.Fatalf("the old visit reads as %+v %v %v", v, ok, err)
		}
		s.Close()
	}
}

// addClip gives a visit a clip of n bytes.
func addClip(t *testing.T, s *Store, run, id string, n int) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(src, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, err := s.SaveClip(run, id, src)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func clipOf(t *testing.T, s *Store, run, id string) VisitRow {
	t.Helper()
	v, _, ok, err := s.Visit(run, id)
	if err != nil || !ok {
		t.Fatalf("visit %s: %v %v", id, ok, err)
	}
	return v
}

func TestSavingAVisitAgainKeepsItsClip(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	id := addVisit(t, s, run, 1, clearT0, "card", 0.9, nil, "")
	rel := addClip(t, s, run, id, 100)
	addVisit(t, s, run, 1, clearT0, "card", 0.9, nil, "") // saved again
	v := clipOf(t, s, run, id)
	if v.ClipFile != rel || v.ClipBytes != 100 || !exists(filepath.Join(s.MediaDir(), rel)) || !picturePath(rel) {
		t.Errorf("after saving again: %+v", v)
	}
	if e := effByID(t, s, run, id); e.ClipFile != rel {
		t.Errorf("read with the marks: %+v", e)
	}
	if n, err := s.ClipBytes(); err != nil || n != 100 {
		t.Errorf("clips take %d, %v", n, err)
	}
	if _, err := s.SaveClip(run, "no-such-visit", "x"); !errors.Is(err, ErrNoVisit) {
		t.Errorf("a clip for no visit: %v", err)
	}
}

func clearClips(t *testing.T, s *Store, before time.Time, max int64) ClearedClips {
	t.Helper()
	c, err := s.ClearClips(context.Background(), before, max)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClipsGoByAgeAndThenTheOldestForRoom(t *testing.T) {
	s := open(t)
	live, replay := beginRun(t, s, clearT0, "live"), beginRun(t, s, clearT0.Add(time.Hour), "replay")
	var ids, files []string
	for i := range 4 {
		id := addVisit(t, s, live, int64(i+1), clearT0.AddDate(0, 0, i), "card", 0.9, nil, "")
		ids, files = append(ids, id), append(files, addClip(t, s, live, id, 1000))
	}
	rid := addVisit(t, s, replay, 1, clearT0, "card", 0.9, nil, "")
	rfile := addClip(t, s, replay, rid, 1000)
	there := func(rel string) bool { return exists(filepath.Join(s.MediaDir(), rel)) }

	if c := clearClips(t, s, time.Time{}, 0); c != (ClearedClips{}) {
		t.Errorf("with no limits: %+v", c)
	}
	// By age: only the first. It also counts for the room.
	c := clearClips(t, s, clearT0.AddDate(0, 0, 1), 3000)
	if c != (ClearedClips{Old: 1, OldBytes: 1000}) || there(files[0]) || !there(files[1]) {
		t.Errorf("by age: %+v", c)
	}
	if v := clipOf(t, s, live, ids[0]); v.ClipFile != "" || v.ClipBytes != 0 || v.BestFile == "" || !there(v.BestFile) {
		t.Errorf("the visit after its clip went: %+v", v)
	}
	// By room: the oldest first, until the rest fits.
	c = clearClips(t, s, time.Time{}, 1500)
	if c != (ClearedClips{Over: 2, OverBytes: 2000}) || there(files[1]) || there(files[2]) || !there(files[3]) {
		t.Errorf("by room: %+v", c)
	}
	if !there(rfile) || clipOf(t, s, replay, rid).ClipFile != rfile {
		t.Error("a replay's clip was cleared")
	}
}

func TestClearingClipsNeverLeavesThePictureFolder(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	outside := filepath.Join(filepath.Dir(s.MediaDir()), "keep.mp4")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var ids []string
	bad := []string{"../keep.mp4", outside, ""}
	for i, file := range bad {
		id := addVisit(t, s, run, int64(i+1), clearT0.Add(time.Duration(i)*time.Hour), "card", 0.9, nil, "")
		ids = append(ids, id)
		if file == "" { // a row that names a picture
			file = clipOf(t, s, run, id).BestFile
			bad[i] = file
		}
		if _, err := s.db.Exec(`UPDATE visits SET clip_file=?, clip_bytes=10 WHERE id=?`, file, id); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.ClearClips(context.Background(), clearT0.AddDate(1, 0, 0), 1)
	if err == nil || c != (ClearedClips{}) {
		t.Errorf("cleared %+v, %v", c, err)
	}
	if !exists(outside) || !exists(filepath.Join(s.MediaDir(), bad[2])) {
		t.Error("a file that is not a clip in the folder was deleted")
	}
	for i, id := range ids {
		if clipOf(t, s, run, id).ClipFile != bad[i] {
			t.Error("a row that was refused was changed")
		}
	}
}
