package main

import (
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/sound"
	"lifercam/internal/store"
)

func TestABirdNeverRecordedInTheStateIsNotHeard(t *testing.T) {
	counts, err := birdid.ReadCounts(answer(t, t.TempDir(), 12, "sp10"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := birdid.NewPlace(&birdid.Labels{Edition: "v2026", IDs: testIDs()}, counts, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &where{}
	w.now.Store(&placeNow{place: p})
	// The answer's state has records of sp10 and sp20 alone.
	for id, want := range map[string]bool{"sp10": true, "sp20": true, "sp01": false, "not-on-any-list": false} {
		if got := w.HeardHere(id); got != want {
			t.Errorf("%s: heard here %v, want %v", id, got, want)
		}
	}
	// With the country alone, its list decides.
	counts.State, counts.Tables.StateYear, counts.Tables.StateMonth = nil, nil, nil
	if p, err = birdid.NewPlace(&birdid.Labels{Edition: "v2026", IDs: testIDs()}, counts, nil, nil); err != nil {
		t.Fatal(err)
	}
	w.now.Store(&placeNow{place: p})
	if !w.HeardHere("sp01") || w.HeardHere("not-on-any-list") {
		t.Error("the country's list did not decide")
	}
	// With no place nothing is left out.
	var none *where
	if !none.HeardHere("anything") {
		t.Error("a bird was left out with no place")
	}
}

func TestABirdRareInTheStateThisMonthMustBeHeardMoreClearly(t *testing.T) {
	counts, err := birdid.ReadCounts(answer(t, t.TempDir(), 12, "sp10"))
	if err != nil {
		t.Fatal(err)
	}
	// A December with a million records: sp10 common, sp20 99 records, sp01 none.
	counts.Tables.StateMonth.N = 1_000_000
	counts.Tables.StateMonth.Records = map[string]float64{"sp10": 30_000, "sp20": 99}
	p, err := birdid.NewPlace(&birdid.Labels{Edition: "v2026", IDs: testIDs()}, counts, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &where{}
	w.now.Store(&placeNow{place: p, month: 12})
	near := func(got, want float64) bool { return got > want-1e-9 && got < want+1e-9 }
	if got := w.HeardFloor("sp10"); got != sound.DefaultFloor {
		t.Errorf("a common bird needs %v", got)
	}
	if got := w.HeardFloor("sp20"); !near(got, 0.001/(0.001+0.0001)) { // (99 + 1) in a million
		t.Errorf("a bird with 99 records in a million needs %v, want about 0.909", got)
	}
	if got := w.HeardFloor("sp01"); !near(got, 0.001/(0.001+0.000001)) {
		t.Errorf("a bird with no record this month needs %v, want about 0.999", got)
	}
	// A small table cannot rule a bird out: none of 3,000 records still leaves 0.75.
	counts.Tables.StateMonth.N = 3000
	counts.Tables.StateMonth.Records = map[string]float64{"sp10": 2000}
	if p, err = birdid.NewPlace(&birdid.Labels{Edition: "v2026", IDs: testIDs()}, counts, nil, nil); err != nil {
		t.Fatal(err)
	}
	w.now.Store(&placeNow{place: p, month: 12})
	if got := w.HeardFloor("sp20"); !near(got, 0.75) {
		t.Errorf("none of 3,000 records: needs %v, want 0.75", got)
	}
	// Without a table for the state and month, the usual floor for every bird.
	counts.Tables.StateMonth = nil
	if p, err = birdid.NewPlace(&birdid.Labels{Edition: "v2026", IDs: testIDs()}, counts, nil, nil); err != nil {
		t.Fatal(err)
	}
	w.now.Store(&placeNow{place: p, month: 12})
	if got := w.HeardFloor("sp01"); got != sound.DefaultFloor {
		t.Errorf("with no month table a bird needs %v", got)
	}
	var none *where
	if got := none.HeardFloor("anything"); got != sound.DefaultFloor {
		t.Errorf("with no place a bird needs %v", got)
	}
}

func TestHeardRunsAreSavedWithTheirWindows(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	run := store.NewRunID(now, "live")
	if err := st.BeginRun(store.Run{ID: run, Started: now, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	err = saveHeard(st, run)("feeder", []sound.Run{
		{ID: "wren", From: 0, To: 10 * time.Second, P: 0.9, Start: now, End: now.Add(10 * time.Second)},
		{ID: "untimed", To: 5 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	heard, err := st.HeardIn("", time.Time{}, time.Time{})
	if err != nil || len(heard) != 1 || heard[0].Species != "wren" {
		t.Fatalf("%+v %v", heard, err)
	}
}
