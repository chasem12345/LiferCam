package birdid

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// ReadSpeciesList reads a species list file such as species-us.json:
// {"ids": ["avibase-...", ...]}. It is the list of species that occur where
// the camera is, which NameCrops uses to rule out birds that cannot be there.
func ReadSpeciesList(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("birdid: the species list %s cannot be read: %w", path, err)
	}
	var doc struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("birdid: the species list %s is not valid: %w", path, err)
	}
	if len(doc.IDs) == 0 {
		return nil, errors.New("birdid: the species list " + path + " has no ids")
	}
	for i, id := range doc.IDs {
		if !ValidBirdID(id) {
			return nil, fmt.Errorf("birdid: the species list %s has an unusable id at position %d", path, i)
		}
	}
	return doc.IDs, nil
}

// Name is one species' names.
type Name struct {
	Common      string `json:"common"`
	Scientific  string `json:"scientific"`
	Family      string `json:"family"`
	FamilyLatin string `json:"familyLatin"`
}

// Names maps species ids to their names (bird_names_v2026.json).
type Names struct {
	birds map[string]Name
}

// ReadNames reads a names file: {"birds": {"avibase-...": {"common": ...}}}.
func ReadNames(path string) (*Names, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("birdid: the names file %s cannot be read: %w", path, err)
	}
	var doc struct {
		Birds map[string]Name `json:"birds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("birdid: the names file %s is not valid: %w", path, err)
	}
	if len(doc.Birds) == 0 {
		return nil, errors.New("birdid: the names file " + path + " has no birds")
	}
	return &Names{birds: doc.Birds}, nil
}

// Common is the common name of species id, "" when the id is unknown.
func (n *Names) Common(id string) string {
	if n == nil {
		return ""
	}
	return n.birds[id].Common
}

// Scientific is the scientific name of species id, "" when the id is unknown.
func (n *Names) Scientific(id string) string {
	if n == nil {
		return ""
	}
	return n.birds[id].Scientific
}

// Family is the family name of species id, "" when the id is unknown.
func (n *Names) Family(id string) string {
	if n == nil {
		return ""
	}
	return n.birds[id].Family
}

// Len is how many species the file names.
func (n *Names) Len() int {
	if n == nil {
		return 0
	}
	return len(n.birds)
}
