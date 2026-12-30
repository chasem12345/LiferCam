package main

import (
	"errors"
	"fmt"

	"lifercam/internal/birdid"
)

// openPlace is the place the live program would filter by (cmd/lifercam,
// place.go), for one month of the place pack; nil when no pack was asked for.
// labelsDir holds the picture model's labels, which say which species there
// are; edition is the sound model's.
func openPlace(o options, names *birdid.Names, edition string) (*birdid.Place, error) {
	if o.places == "" {
		return nil, nil
	}
	if o.labels == "" || o.country == "" || o.month < 1 || o.month > 12 {
		return nil, errors.New("-places needs -labels, -country and -month (1 to 12)")
	}
	labels, err := birdid.ReadLabels(o.labels)
	if err != nil {
		return nil, err
	}
	if labels.Edition != edition {
		return nil, fmt.Errorf("the sound files are for the species list %s and the place for %s", edition, labels.Edition)
	}
	pack, err := birdid.OpenPlaces(o.places)
	if err != nil {
		return nil, err
	}
	counts, err := pack.Counts(o.country, o.state, o.month)
	if err != nil {
		return nil, err
	}
	p, err := birdid.NewPlace(labels, counts, nil, names)
	if err != nil {
		return nil, err
	}
	if !p.Active() {
		return nil, errors.New("the place has no usable species list")
	}
	return p, nil
}
