package sound

// The rare-bird rule is LiferCam's own, not part of LiferList's rules. LiferList
// scores a recording somebody uploaded and will look at. A box that listens all
// day with nobody watching hears thousands of windows, and the model now and
// then gives a passing score to a bird that is hardly ever recorded in the
// place that month (a Bobolink in Oklahoma in December). Such a bird has to be
// heard more clearly before it counts.

// RareShare is the share of a state's records for the month from which a
// species is common enough to be heard at the usual floor: one record in a
// thousand.
const RareShare = 0.001

// RareFloor is the floor for a species by its share of the place's records
// for the month. From RareShare up it is DefaultFloor. Below, it is the p at
// which the model's odds make up for how much rarer the bird is than
// RareShare: RareShare / (RareShare + share). So a bird ten times rarer needs
// 0.91, a hundred times rarer 0.99, and a bird with no share at all is never
// heard (its floor is above every p).
func RareFloor(share float64) float64 {
	if !(share > 0) {
		return 2
	}
	return max(DefaultFloor, RareShare/(RareShare+share))
}

// PlaceData is what the place rules ask of a place: what *birdid.Place is. A
// nil *birdid.Place answers that nothing is known.
type PlaceData interface {
	Recorded(id string) (recorded, known bool)
	Listed(id string) (listed, known bool)
	MonthShare(id string) (share float64, known bool)
}

// HeardHere says whether a species can be heard in a place at all, whichever
// model heard it. A species with no record in the state is left out: there is
// no waiting for a yes with a sound. With a country and no state (or no table
// for the state) the country's list decides. With no place nothing is left out.
func HeardHere(p PlaceData, id string) bool {
	if recorded, known := p.Recorded(id); known {
		return recorded
	}
	listed, known := p.Listed(id)
	return !known || listed
}

// HeardFloor is how sure a model must be of a species in a place this month:
// more than usual for a bird that is rare in the state in this month
// (RareFloor). Without a table for the state and month it is the usual floor.
func HeardFloor(p PlaceData, id string) float64 {
	share, known := p.MonthShare(id)
	if !known {
		return DefaultFloor
	}
	return RareFloor(share)
}
