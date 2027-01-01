package store

import "testing"

func TestTheShelfIsEachSpeciesFirstAndNewestCountedVisit(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	if sh, err := s.Shelf(); err != nil || len(sh) != 0 {
		t.Fatalf("an empty shelf: %v %v", sh, err)
	}
	ids := cardVisits(t, s, run, 3)
	yes(t, s, "wren")
	only := addVisit(t, s, run, 10, day(2), "wren", 0.9, nil, "")
	addVisit(t, s, run, 11, day(9), "jay", 0.9, nil, "") // waiting for a yes: not counted
	replay := beginRun(t, s, day(1), "replay")
	addVisit(t, s, replay, 1, day(20), "card", 0.9, nil, "")

	shelf, err := s.Shelf()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, sh := range shelf {
		got[sh.Species] = [2]string{sh.First.ID, sh.Newest.ID}
		if sh.First.Species != sh.Species || sh.Newest.ClipFile == "" && sh.Species == "card" {
			t.Errorf("%s: %+v", sh.Species, sh)
		}
	}
	if len(got) != 2 || got["card"] != [2]string{ids[0], ids[2]} || got["wren"] != [2]string{only, only} {
		t.Errorf("shelf %v", got)
	}
}

func TestKeptVisitsAreListedNewestFirst(t *testing.T) {
	s := open(t)
	run := beginRun(t, s, clearT0, "live")
	ids := cardVisits(t, s, run, 3)
	keep(t, s, run, ids[0], true)
	keep(t, s, run, ids[2], true)
	kept, err := s.KeptVisits()
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 || kept[0].ID != ids[2] || kept[1].ID != ids[0] || kept[0].Species != "card" {
		t.Errorf("%+v", kept)
	}
}
