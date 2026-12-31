package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// warnings catches what the store logs, and counts the lines of a level.
func warnings(s *Store) (count func(level string) int) {
	var out bytes.Buffer
	s.SetLog(slog.New(slog.NewTextHandler(&out, nil)))
	return func(level string) int { return strings.Count(out.String(), "level="+level) }
}

// placeOf is where a visit's clip is, checked against what the database says.
func placeOf(t *testing.T, s *Store, run, id string) (rel, file string) {
	t.Helper()
	rel = clipOf(t, s, run, id).ClipFile
	if rel == "" {
		return "", ""
	}
	where, ok, err := s.ClipPlace(rel)
	if err != nil || !ok {
		t.Fatalf("where %s is: %v %v", rel, ok, err)
	}
	return rel, filepath.Join(s.clipDir(where), filepath.FromSlash(rel))
}

// liveClips makes a live run of n visits, a day apart, and says how to give
// one a clip.
func liveClips(t *testing.T, s *Store, n int) (run string, ids []string) {
	t.Helper()
	run = beginRun(t, s, clearT0, "live")
	for i := range n {
		ids = append(ids, addVisit(t, s, run, int64(i+1), clearT0.AddDate(0, 0, i), "card", 0.9, nil, ""))
	}
	// With a yes, the first and newest visit are never cleared.
	if err := s.SetFeeder("card", AnswerYes); err != nil {
		t.Fatal(err)
	}
	return run, ids
}

func TestAClipGoesToTheClipFolder(t *testing.T) {
	s := open(t)
	dir := t.TempDir()
	s.SetClipFolder(dir + "/")
	run, ids := liveClips(t, s, 1)
	rel := addClip(t, s, run, ids[0], 100)
	if !exists(filepath.Join(dir, rel)) || exists(filepath.Join(s.MediaDir(), rel)) || !exists(filepath.Join(dir, ClipMark)) {
		t.Error("the clip is not in the clip folder alone")
	}
	if where, ok, err := s.ClipPlace(rel); where != dir || !ok || err != nil {
		t.Errorf("recorded as in %q %v %v", where, ok, err)
	}
	if n, err := s.ClipBytes(); n != 100 || err != nil {
		t.Errorf("clips take %d, %v", n, err)
	}
	f, err := s.OpenAwayClip(dir, rel)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, bad := range []string{"../x.mp4", "/etc/passwd", ClipMark} {
		if f, err := s.OpenAwayClip(dir, bad); err == nil {
			f.Close()
			t.Errorf("%s was opened", bad)
		}
	}
}

// A share mounted elsewhere is another file system: the clip is copied.
func TestAClipIsCopiedToAnotherFileSystem(t *testing.T) {
	dir, err := os.MkdirTemp("/dev/shm", "lifercam-test-*")
	if err != nil {
		t.Skip("no second file system to copy to")
	}
	defer os.RemoveAll(dir)
	s := open(t)
	s.SetClipFolder(dir)
	run, ids := liveClips(t, s, 1)
	rel := addClip(t, s, run, ids[0], 100)
	if st, err := os.Stat(filepath.Join(dir, rel)); err != nil || st.Size() != 100 || exists(filepath.Join(dir, rel)+".part") {
		t.Errorf("the copy: %v %v", st, err)
	}
}

func TestAClipStaysWithThePicturesWhenTheFolderIsAway(t *testing.T) {
	s := open(t)
	count := warnings(s)
	dir := filepath.Join(t.TempDir(), "share")
	s.SetClipFolder(dir)
	run, ids := liveClips(t, s, 6)
	local := func(rel string) bool { return exists(filepath.Join(s.MediaDir(), rel)) }

	// Two clips while it is missing: both kept, one warning, no folder made.
	for _, id := range ids[:2] {
		if rel := addClip(t, s, run, id, 10); !local(rel) {
			t.Errorf("%s is not with the pictures", rel)
		}
	}
	if count("WARN") != 1 || exists(dir) {
		t.Errorf("warnings %d, folder made %v", count("WARN"), exists(dir))
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if rel := addClip(t, s, run, ids[2], 10); local(rel) || !exists(filepath.Join(dir, rel)) || count("INFO") != 1 {
		t.Errorf("after it came back: %s", rel)
	}

	// An unmounted drive leaves an empty folder: it has no mark, so nothing is
	// put in it. That is a new outage, with a warning of its own.
	if err := os.Rename(dir, dir+"-drive"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids[3:5] {
		if rel := addClip(t, s, run, id, 10); !local(rel) {
			t.Errorf("%s went into the empty mount point", rel)
		}
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 || count("WARN") != 2 {
		t.Errorf("the mount point holds %v, %v; warnings %d", left, err, count("WARN"))
	}
}

func TestAClipStaysWithThePicturesWhenTheFolderCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write anywhere")
	}
	s := open(t)
	count := warnings(s)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) }) //nolint:errcheck
	s.SetClipFolder(dir)
	run, ids := liveClips(t, s, 2)
	for _, id := range ids {
		if rel := addClip(t, s, run, id, 10); !exists(filepath.Join(s.MediaDir(), rel)) {
			t.Errorf("%s is not with the pictures", rel)
		}
	}
	if count("WARN") != 1 {
		t.Errorf("warnings: %d", count("WARN"))
	}
	if err := s.CheckClipFolder(dir); err == nil || !strings.Contains(err.Error(), "cannot write") {
		t.Errorf("checking it: %v", err)
	}
}

// threeClips has a clip with the pictures, one in folder a and one in folder b,
// oldest first, and the setting back on the data folder.
func threeClips(t *testing.T, s *Store) (run string, ids, files []string, a, b string) {
	t.Helper()
	run, ids = liveClips(t, s, 4) // the newest visit's pictures are protected
	a, b = t.TempDir(), t.TempDir()
	for i, dir := range []string{"", a, b} {
		s.SetClipFolder(dir)
		addClip(t, s, run, ids[i], 1000)
	}
	s.SetClipFolder("")
	for _, id := range ids[:3] {
		_, file := placeOf(t, s, run, id)
		if !exists(file) {
			t.Fatalf("%s is not there", file)
		}
		files = append(files, file)
	}
	if !strings.HasPrefix(files[0], s.MediaDir()) || !strings.HasPrefix(files[1], a) || !strings.HasPrefix(files[2], b) {
		t.Fatalf("after changing the setting: %v", files)
	}
	return run, ids, files, a, b
}

func TestClipsAreClearedInEveryFolder(t *testing.T) {
	s := open(t)
	run, ids, files, a, _ := threeClips(t, s)
	// The first visit is the species' first, which is never cleared.
	c := clearClips(t, s, time.Time{}, 1000)
	if c.Over != 2 || c.OverBytes != 2000 || !exists(files[0]) || exists(files[1]) || exists(files[2]) {
		t.Errorf("cleared %+v", c)
	}
	if v := clipOf(t, s, run, ids[1]); v.ClipFile != "" || v.ClipBytes != 0 {
		t.Errorf("the visit still has %+v", v)
	}
	if exists(filepath.Dir(files[1])) || !exists(filepath.Join(a, ClipMark)) {
		t.Error("the empty folders were not tidied, or the folder itself was touched")
	}
}

func TestClipsInAFolderThatIsAwayWait(t *testing.T) {
	s := open(t)
	count := warnings(s)
	run, ids, files, a, _ := threeClips(t, s)
	if err := os.Rename(a, a+"-away"); err != nil {
		t.Fatal(err)
	}
	// The one that is away is neither cleared nor counted: 2000 bytes can be
	// reached, so nothing more has to go.
	if c := clearClips(t, s, time.Time{}, 2000); c != (ClearedClips{}) {
		t.Errorf("cleared %+v", c)
	}
	c := clearClips(t, s, clearT0.AddDate(1, 0, 0), 0)
	if c.Old != 1 || exists(files[2]) || clipOf(t, s, run, ids[1]).ClipFile == "" || count("WARN") != 1 {
		t.Errorf("cleared %+v, warnings %d", c, count("WARN"))
	}
	refs := []VisitRef{{Run: run, ID: ids[1]}}
	if _, err := s.DeleteVisits(refs, ""); !errors.Is(err, ErrClipFolder) {
		t.Errorf("deleting while away: %v", err)
	}
	if v := clipOf(t, s, run, ids[1]); v.BestFile == "" || !exists(filepath.Join(s.MediaDir(), v.BestFile)) {
		t.Error("something of the visit was removed")
	}
	if err := os.Rename(a+"-away", a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteVisits(refs, ""); err != nil || exists(files[1]) {
		t.Errorf("deleting once back: %v", err)
	}
}

func TestAMissingClipInAFolderThatIsThereCountsAsCleared(t *testing.T) {
	s := open(t)
	run, ids, files, _, _ := threeClips(t, s)
	for _, f := range files[1:] {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeleteVisits([]VisitRef{{Run: run, ID: ids[1]}}, ""); err != nil {
		t.Errorf("deleting: %v", err)
	}
	c, err := s.ClearClips(context.Background(), clearT0.AddDate(1, 0, 0), 0)
	if err != nil || c.Old != 1 || clipOf(t, s, run, ids[2]).ClipFile != "" {
		t.Errorf("clearing: %+v %v", c, err)
	}
}

func TestCheckingAClipFolder(t *testing.T) {
	s := open(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for bad, says := range map[string]string{
		"clips":                      "whole path",
		filepath.Join(dir, "absent"): "not there",
		file:                         "a file",
	} {
		if err := s.CheckClipFolder(bad); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if err := s.CheckClipFolder(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 || !exists(filepath.Join(dir, ClipMark)) {
		t.Errorf("after checking the folder holds %v", left)
	}
}

// A dead share may not answer at all.
func TestAClipStaysWithThePicturesWhenTheFolderDoesNotAnswer(t *testing.T) {
	wait, before := clipPutWait, beforePut
	answers := make(chan struct{})
	clipPutWait, beforePut = 200*time.Millisecond, func() { <-answers }
	defer func() { clipPutWait, beforePut = wait, before }()
	s := open(t)
	count := warnings(s)
	dir := t.TempDir()
	s.SetClipFolder(dir)
	run, ids := liveClips(t, s, 3)
	local := func(rel string) bool { return exists(filepath.Join(s.MediaDir(), rel)) }
	for _, id := range ids[:2] { // the second is not even tried
		if rel := addClip(t, s, run, id, 10); !local(rel) {
			t.Errorf("%s is not with the pictures", rel)
		}
	}
	if count("WARN") != 1 {
		t.Errorf("warnings: %d", count("WARN"))
	}
	// The share answers again: the copy that was stuck ends and leaves nothing.
	close(answers)
	for range 500 {
		s.clipMu.Lock()
		stuck := s.stuck[dir]
		s.clipMu.Unlock()
		if !stuck {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if late := clipOf(t, s, run, ids[0]).ClipFile; exists(filepath.Join(dir, late)) || !local(late) {
		t.Errorf("the late copy of %s was left in the folder", late)
	}
	if rel := addClip(t, s, run, ids[2], 10); local(rel) || !exists(filepath.Join(dir, rel)) {
		t.Errorf("after it answered: %s", rel)
	}
}
