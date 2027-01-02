package store

import (
	"testing"
	"time"
)

func TestAHeldRunIsInNoListUntilItIsReleased(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 26, 7, 0, 0, 0, time.UTC)
	live := beginRun(t, s, t0, "live")
	h := heardRun("feeder", "crane", t0, 5*time.Second)
	h.Held = true
	if err := s.SaveHeard(live, []Heard{h}); err != nil {
		t.Fatal(err)
	}
	end := t0.Add(time.Hour)
	shown := func() []int {
		t.Helper()
		in, err1 := s.HeardIn("", t0.Add(-time.Hour), end)
		near, err2 := s.HeardNear("feeder", t0, end)
		between, err3 := s.HeardBetween(t0, end)
		anyHeard, err4 := s.HeardAny(t0, end)
		newest, err5 := s.NewestHeard(10)
		runs, err6 := s.HeardRuns("", time.Time{}, time.Time{})
		_, last, err7 := s.LastHeard()
		_, until, err8 := s.HeardUntil("crane")
		_, before, err9 := s.HeardBefore("crane", end)
		for _, err := range []error{err1, err2, err3, err4, err5, err6, err7, err8, err9} {
			if err != nil {
				t.Fatal(err)
			}
		}
		n := []int{len(in), len(near), len(between), 0, len(newest), len(runs), 0, 0, 0}
		for i, b := range map[int]bool{3: anyHeard, 6: last, 7: until, 8: before} {
			if b {
				n[i] = 1
			}
		}
		return n
	}
	for i, n := range shown() {
		if n != 0 {
			t.Errorf("question %d shows a held run", i)
		}
	}
	// It is there to be looked at.
	got, ok, err := s.HeardByID(1)
	if err != nil || !ok || !got.Held {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	h.Held = false
	if err := s.SaveHeard(live, []Heard{h}); err != nil {
		t.Fatal(err)
	}
	// The dawn chorus (HeardBetween) has only what counts: a species with a yes.
	if err := s.SetFeeder("crane", AnswerYes); err != nil {
		t.Fatal(err)
	}
	for i, n := range shown() {
		if n != 1 {
			t.Errorf("question %d after the release: %d", i, n)
		}
	}
}
