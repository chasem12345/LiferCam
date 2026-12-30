package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// NameBook is the names file read for the page: it turns an id into words and
// a typed name into an id. (internal/birdid reads the same file for naming but
// does not list the species, and is not changed for this.)
type NameBook struct {
	birds  map[string]nameEntry
	byName map[string]string // lower-case common or scientific name -> id
	list   []string          // common names, sorted
}

type nameEntry struct {
	Common     string `json:"common"`
	Scientific string `json:"scientific"`
}

// ReadNameBook reads a names file: {"birds": {"avibase-...": {"common": ...}}}.
func ReadNameBook(path string) (*NameBook, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("web: the names file %s cannot be read: %w", path, err)
	}
	var doc struct {
		Birds map[string]nameEntry `json:"birds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("web: the names file %s is not valid: %w", path, err)
	}
	if len(doc.Birds) == 0 {
		return nil, errors.New("web: the names file " + path + " has no birds")
	}
	return newNameBook(doc.Birds), nil
}

func newNameBook(birds map[string]nameEntry) *NameBook {
	b := &NameBook{birds: birds, byName: map[string]string{}}
	for id, e := range birds {
		if c := strings.ToLower(strings.TrimSpace(e.Common)); c != "" {
			b.byName[c] = id
			b.list = append(b.list, e.Common)
		}
	}
	for id, e := range birds { // common names win over scientific ones
		if s := strings.ToLower(strings.TrimSpace(e.Scientific)); s != "" {
			if _, taken := b.byName[s]; !taken {
				b.byName[s] = id
			}
		}
	}
	sort.Strings(b.list)
	return b
}

// Common is the common name of species id, "" when the id is unknown.
func (b *NameBook) Common(id string) string { return b.birds[id].Common }

// Scientific is the scientific name of species id, "" when the id is unknown.
func (b *NameBook) Scientific(id string) string { return b.birds[id].Scientific }

// Lookup finds the id of a typed common or scientific name, ignoring case.
func (b *NameBook) Lookup(name string) (string, bool) {
	id, ok := b.byName[strings.ToLower(strings.TrimSpace(name))]
	return id, ok
}

// CommonNames lists every common name, sorted, for the typing list.
func (b *NameBook) CommonNames() []string { return b.list }

// finder is what Server uses, when its Names offers it, to turn typed words
// into a species id and to offer the known names.
type finder interface {
	Lookup(name string) (string, bool)
	CommonNames() []string
}
