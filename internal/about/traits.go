package about

// Diet, habitat and migration, from a table packed inside the program. The
// table is made by tools/avonet from AVONET (Tobias et al. 2022, CC BY 4.0;
// internal/notices/texts/avonet-NOTICE.txt) for the species of the names file.

import (
	_ "embed"
	"strings"
	"sync"
)

// TraitsCredit is shown with the lines, with a link to the data and to its
// licence.
const (
	TraitsCredit     = "From AVONET (Tobias et al. 2022), put into plain words"
	TraitsURL        = "https://doi.org/10.6084/m9.figshare.16586228.v7"
	TraitsLicense    = "CC BY 4.0"
	TraitsLicenseURL = "https://creativecommons.org/licenses/by/4.0/"
)

// traits.tsv: a line a species, "id <tab> diet habitat migration", each one
// letter, "-" where AVONET does not say.
//
//go:embed traits.tsv
var traitsTable string

// Diets, Habitats and Migrations turn the table's letters into the words the
// page says. The names on the left are AVONET's own, for tools/avonet.
var (
	Diets = []Trait{
		{"Frugivore", 'f', "Eats mostly fruit"},
		{"Granivore", 's', "Eats mostly seeds and nuts"},
		{"Nectarivore", 'n', "Eats mostly nectar"},
		{"Herbivore terrestrial", 'h', "Eats mostly leaves, buds and other plants"},
		{"Herbivore aquatic", 'w', "Eats mostly water plants"},
		{"Invertivore", 'i', "Eats mostly insects and other small creatures"},
		{"Vertivore", 'v', "Eats mostly birds, mammals, reptiles and other animals with backbones"},
		{"Aquatic predator", 'q', "Eats mostly fish and other water animals"},
		{"Scavenger", 'c', "Eats mostly dead animals and scraps"},
		{"Omnivore", 'o', "Eats both plants and animals"},
	}
	Habitats = []Trait{
		{"Forest", 'f', "Lives in forest"},
		{"Woodland", 'w', "Lives in open woodland"},
		{"Shrubland", 's', "Lives in shrubs and scrub"},
		{"Grassland", 'g', "Lives in grassland"},
		{"Desert", 'd', "Lives in dry, open country"},
		{"Rock", 'r', "Lives in rocky places"},
		{"Human Modified", 'h', "Lives around people, in towns and on farms"},
		{"Wetland", 'm', "Lives in wetlands"},
		{"Riverine", 'v', "Lives along rivers and streams"},
		{"Coastal", 'c', "Lives on the coast"},
		{"Marine", 'o', "Lives at sea"},
	}
	Migrations = []Trait{
		{"1", '1', "Stays all year"},
		{"2", '2', "Partly migrates: some birds move, or they go only short distances"},
		{"3", '3', "Migrates"},
	}
)

// Trait is one value: AVONET's name for it, the table's letter and the words.
type Trait struct {
	AVONET string
	Letter byte
	Words  string
}

var table = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	for line := range strings.Lines(traitsTable) {
		id, codes, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if ok && len(codes) == 3 {
			m[id] = codes
		}
	}
	return m
})

func words(list []Trait, letter byte) string {
	for _, t := range list {
		if t.Letter == letter {
			return t.Words
		}
	}
	return ""
}

// Traits are the lines the page says about a species, none when the table does
// not have it.
func Traits(id string) []string {
	codes, ok := table()[id]
	if !ok {
		return nil
	}
	var out []string
	for i, list := range [][]Trait{Diets, Habitats, Migrations} {
		// AVONET's "stays all year" is for the species over its whole range
		// and is wrong at many feeders (it has the American Goldfinch so), so
		// it is not said: the chart of months shows when the bird is around, and the
		// line above it ("Here all year" too) is read from the state's own records.
		if i == 2 && codes[i] == '1' {
			continue
		}
		if w := words(list, codes[i]); w != "" {
			out = append(out, w)
		}
	}
	return out
}
