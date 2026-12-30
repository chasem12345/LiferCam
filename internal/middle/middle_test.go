package middle_test

import (
	"math"
	"testing"

	"lifercam/internal/birdid"
	"lifercam/internal/middle"
)

func TestEveryCountryAndStateThePackCanHoldHasAMiddle(t *testing.T) {
	for _, p := range birdid.CoveredPlaces() {
		code := p.State
		if code == "" {
			code = p.Country
		}
		lat, lon, ok := middle.Of(code)
		if !ok || lat < 14 || lat > 75 || lon < -160 || lon > 2 {
			t.Errorf("%s: %v %v %v", code, lat, lon, ok)
		}
	}
}

// Rough positions anyone can check on a map.
func TestTheMiddlesAreWhereTheyShouldBe(t *testing.T) {
	for code, want := range map[string][2]float64{
		"US": {39.8, -99}, "US-OK": {35.6, -97.5}, "US-HI": {19.6, -155.5}, "US-DC": {38.9, -77},
		"MX-CMX": {19.3, -99.1}, "GB-SCT": {56.8, -4.2}, "GB-NIR": {54.6, -6.7}, "CA-ON": {50, -86},
	} {
		lat, lon, _ := middle.Of(code)
		if math.Abs(lat-want[0]) > 1.5 || math.Abs(lon-want[1]) > 2 {
			t.Errorf("%s: %v %v, expected about %v", code, lat, lon, want)
		}
	}
	if _, _, ok := middle.Of("FR"); ok {
		t.Error("a country the pack cannot hold has a middle")
	}
}
