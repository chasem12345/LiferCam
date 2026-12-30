package main

import (
	"math"
	"strings"
	"testing"
)

func TestTheMiddleIsThatOfTheLargestPiece(t *testing.T) {
	big := ring{{10, 40}, {14, 40}, {14, 42}, {10, 42}, {10, 40}}
	lon, lat, area := centre(big)
	if math.Abs(lon-12) > 1e-9 || math.Abs(lat-41) > 1e-9 || area <= 0 {
		t.Fatal(lon, lat, area)
	}
	if _, err := table(map[string][]ring{"US": {big}}); err == nil || !strings.Contains(err.Error(), "US-AL") {
		t.Errorf("a missing area is not an error: %v", err)
	}
}
