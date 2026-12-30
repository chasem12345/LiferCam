package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// addSound records a run of sound with a recording and a picture of n bytes
// each, and returns it as it then reads.
func addSound(t *testing.T, s *Store, run, species string, at time.Time, n int) HeardRun {
	t.Helper()
	if err := s.SaveHeard(run, []Heard{{Camera: "feeder", Species: species, Start: at, End: at.Add(5 * time.Second), P: 0.8, Windows: 1}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sound, picture := filepath.Join(dir, "s.m4a"), filepath.Join(dir, "s.png")
	for _, f := range []string{sound, picture} {
		if err := os.WriteFile(f, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveSound(run, "feeder", species, at, sound, picture); err != nil {
		t.Fatal(err)
	}
	all, err := s.HeardRuns(run, at, at.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range all {
		if h.Species == species {
			return h
		}
	}
	t.Fatal("the run is not there")
	return HeardRun{}
}

func soundThere(s *Store, h HeardRun) bool {
	a := exists(filepath.Join(s.MediaDir(), h.SoundFile))
	if b := exists(filepath.Join(s.MediaDir(), SoundPicture(h.SoundFile))); a != b {
		panic("a recording and its picture parted")
	}
	return a
}

func TestASoundIsKeptWithItsPictureAndCountsAsClipRoom(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	h := addSound(t, s, run, "amecro:x.1", clearT0, 100)
	if !soundThere(s, h) || !picturePath(h.SoundFile) || h.ID == 0 || h.NotBird {
		t.Fatalf("%+v", h)
	}
	if n, err := s.ClipBytes(); err != nil || n != 200 {
		t.Errorf("clips take %d, %v", n, err)
	}
	got, ok, err := s.HeardByID(h.ID)
	if err != nil || !ok || got.SoundFile != h.SoundFile {
		t.Errorf("by its number: %+v %v %v", got, ok, err)
	}
	if list, err := s.NewestSounds("amecro:x.1", 5); err != nil || len(list) != 1 {
		t.Errorf("newest: %v %v", list, err)
	}
	if err := s.SaveSound(run, "feeder", "nobody", clearT0, "x", ""); !errors.Is(err, ErrNoHeard) {
		t.Errorf("a sound for no run: %v", err)
	}
}

func TestSoundsAreClearedWithTheClipsOldestFirstAndTheRowsStay(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	day := func(n int) time.Time { return clearT0.AddDate(0, 0, n) }
	first := addSound(t, s, run, "wren", day(0), 500)
	id := addVisit(t, s, run, 1, day(1), "card", 0.9, nil, "")
	video := addClip(t, s, run, id, 1000)
	mid := addSound(t, s, run, "wren", day(2), 500)
	id2 := addVisit(t, s, run, 2, day(3), "card", 0.9, nil, "")
	video2 := addClip(t, s, run, id2, 1000)
	late := addSound(t, s, run, "wren", day(4), 500)
	newest := addSound(t, s, run, "wren", day(5), 500)
	there := func(rel string) bool { return exists(filepath.Join(s.MediaDir(), rel)) }

	// By age: the first recording of the species is old enough to go, and stays.
	c := clearClips(t, s, day(1), 0)
	if c != (ClearedClips{}) || !soundThere(s, first) || !soundThere(s, mid) || !there(video) {
		t.Errorf("by age: %+v", c)
	}
	// By room, the two kinds in one line, oldest first: the video of day 1 and
	// the sound of day 2 go. The first recording is older than both and stays.
	c = clearClips(t, s, time.Time{}, 4000)
	if c != (ClearedClips{Over: 2, OverBytes: 2000}) || there(video) || soundThere(s, mid) || !there(video2) || !soundThere(s, first) || !soundThere(s, late) || !soundThere(s, newest) {
		t.Errorf("by room: %+v", c)
	}
	runs, err := s.HeardRuns("", time.Time{}, time.Time{})
	if err != nil || len(runs) != 4 {
		t.Fatalf("the rows: %v %v", runs, err)
	}
	for _, h := range runs {
		if (h.SoundFile != "") != (h.ID != mid.ID) {
			t.Errorf("row %+v", h)
		}
	}
	if n, _ := s.ClipBytes(); n != 4000 {
		t.Errorf("clips take %d", n)
	}
	// Everything is old now: the first and the newest recording of the species
	// are kept back, as a visit's clip is; the one between them goes.
	if clearClips(t, s, day(9), 0); !soundThere(s, first) || soundThere(s, late) || !soundThere(s, newest) || there(video2) {
		t.Error("the first and the newest recording must stay, and only they")
	}
	// A recording the owner says is not that bird holds no place: the newest
	// one loses its, and with nothing else left the first is also the newest.
	if err := s.SetNotBird(newest.ID, true); err != nil {
		t.Fatal(err)
	}
	if clearClips(t, s, day(9), 0); !soundThere(s, first) || soundThere(s, newest) {
		t.Error("a recording that is not the bird was kept back, or the first one went")
	}
	// The kept recordings alone can take more than the room: that is said.
	if c := clearClips(t, s, time.Time{}, 100); c.Over != 0 || !c.KeptOver || !soundThere(s, first) {
		t.Errorf("over with only kept recordings: %+v", c)
	}
}

func TestARunTakenOutCountsNowhereAndCanBePutBack(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	a := addSound(t, s, run, "wren", clearT0, 10)
	addSound(t, s, run, "jay", clearT0.Add(time.Minute), 10)
	count := func() (species, near, newest int, last time.Time) {
		h, err := s.HeardIn("", time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		n, err := s.HeardNear("feeder", clearT0, clearT0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		snd, err := s.NewestSounds("jay", 5)
		if err != nil {
			t.Fatal(err)
		}
		last, _, err = s.LastHeard()
		if err != nil {
			t.Fatal(err)
		}
		return len(h), len(n), len(snd), last
	}
	runs, _ := s.HeardRuns("", time.Time{}, time.Time{})
	jay := runs[0]
	for _, id := range []int64{a.ID, jay.ID} {
		if err := s.SetNotBird(id, true); err != nil {
			t.Fatal(err)
		}
	}
	if sp, near, newest, last := count(); sp != 0 || near != 0 || newest != 0 || !last.IsZero() {
		t.Errorf("taken out: %d %d %d %v", sp, near, newest, last)
	}
	if _, ever, _ := s.HeardOf("wren"); ever {
		t.Error("the wren still counts")
	}
	runs, _ = s.HeardRuns("", time.Time{}, time.Time{})
	if len(runs) != 2 || !runs[0].NotBird || !soundThere(s, a) {
		t.Errorf("the rows and recordings stay: %+v", runs)
	}
	if err := s.SetNotBird(jay.ID, false); err != nil {
		t.Fatal(err)
	}
	if sp, near, newest, last := count(); sp != 1 || near != 1 || newest != 1 || !last.Equal(jay.Start) {
		t.Errorf("put back: %d %d %d %v", sp, near, newest, last)
	}
	if err := s.SetNotBird(999, true); !errors.Is(err, ErrNoHeard) {
		t.Errorf("no such run: %v", err)
	}
}

func TestNeverNameHereCanBeUndone(t *testing.T) {
	s := open(t)
	if err := s.SetFeeder("wren", AnswerYes); err != nil {
		t.Fatal(err)
	}
	c, err := s.ApplyChange(Op{Kind: OpNever, From: "wren"})
	if err != nil {
		t.Fatal(err)
	}
	if fe, _ := s.Feeder(); fe["wren"].Answer != AnswerNever {
		t.Errorf("answer %q", fe["wren"].Answer)
	}
	if _, err := s.UndoChange(c.ID); err != nil {
		t.Fatal(err)
	}
	if fe, _ := s.Feeder(); fe["wren"].Answer != AnswerYes {
		t.Errorf("after undo %q", fe["wren"].Answer)
	}
}
