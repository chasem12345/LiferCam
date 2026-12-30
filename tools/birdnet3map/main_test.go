package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lifercam/internal/sound"
)

func TestLabelsBecomeAMapInOutputOrder(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	labels := write("l.csv", "\uFEFFix,scientific_name,common_name,taxon_group\n"+
		"0,Aus one,\"One, the bird\",Aves\n"+
		"1,Engine,Engine,Anthropogenic\n"+
		"2,Aus nowhere,Lost,Aves\n"+
		"3,Corvus cornix,Hooded Crow,Aves\n"+
		"4,Aus lumped,Lumped,Aves\n"+
		"5,Aus parted,Parted,Aves\n"+
		"6,Aus split,Split,Aves\n")
	names := write("n.json", `{"edition":"v1","birds":{"id-one":{"scientific":"Aus one"},"id-crow":{"scientific":"Corvus corone"},
		"id-lumped":{"scientific":"Aus lumped"},"id-west":{"scientific":"Aus west"},"id-parted":{"scientific":"Aus parted"},"id-split":{"scientific":"Aus split"}}}`)
	// Aus west has no output of its own, Aus split has one.
	cross := write("c.json", `{"also":{"Aus lumped":{"species":["Aus west"]},"Aus parted":{"species":["Aus split"]}}}`)
	out := filepath.Join(dir, "map.json")
	var said strings.Builder
	if err := run(labels, names, cross, out, &said); err != nil {
		t.Fatal(err)
	}
	m, err := sound.ReadLabelMap(out) // the loader checks the hash
	if err != nil {
		t.Fatal(err)
	}
	if m.Labels() != 7 || m.Species() != 6 || m.Edition != "v1" {
		t.Fatalf("%d labels, %d species, %s", m.Labels(), m.Species(), m.Edition)
	}
	got, err := m.Probabilities([]float32{0.1, 0.99, 0.98, 0.3, 0.4, 0.5, 0.6})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range sound.Top(got, 10) {
		ids = append(ids, s.ID)
	}
	want := []string{"id-split", "id-parted", "id-lumped", "id-west", "id-crow", "id-one"}
	if !slices.Equal(ids, want) {
		t.Fatalf("%v", ids)
	}
	if !strings.Contains(said.String(), "6 birds, of which 5 mapped (6 species with the split ones), 1 not") {
		t.Error(said.String())
	}
}

func TestLabelsOutOfOrderAreRefused(t *testing.T) {
	if _, err := readLabels([]byte("ix,scientific_name,common_name,taxon_group\n1,a,a,Aves\n")); err == nil {
		t.Error("accepted")
	}
}
