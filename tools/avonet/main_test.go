package main

import "testing"

func TestAMovedSpeciesIsFoundOnlyWhenThereIsNoDoubt(t *testing.T) {
	birds := map[string]bird{
		"avibase-1": {"Aus primus", "Aidae"},
		"avibase-2": {"Newgenus americanus", "Aidae"}, // was "Old americana"
		"avibase-3": {"Renamed thing", "Aidae"},       // found by number
		"avibase-4": {"Newgenus ruber", "Aidae"},      // two AVONET names end so
		"avibase-5": {"Newgenus niger", "Bidae"},      // another family's
	}
	rows := []row{
		{name: "Aus primus", family: "Aidae"},
		{name: "Old americana", family: "Aidae"},
		{name: "Old other", family: "Aidae", avibase: "AVIBASE-3"},
		{name: "Old rubra", family: "Aidae"},
		{name: "Older rubrum", family: "Aidae"},
		{name: "Old niger", family: "Aidae"},
	}
	found, how := match(birds, [][]row{rows})
	for id, want := range map[string]string{"avibase-1": "Aus primus", "avibase-2": "Old americana", "avibase-3": "Old other", "avibase-4": "", "avibase-5": ""} {
		if found[id].name != want {
			t.Errorf("%s: %q, want %q", id, found[id].name, want)
		}
	}
	if how[byName] != 1 || how[byNumber] != 1 || how[byEpithet] != 1 {
		t.Error(how)
	}
	if got := codes(row{niche: "", level: "Omnivore", habitat: "Forest", m: "3"}); got != "of3" {
		t.Error(got)
	}
}
