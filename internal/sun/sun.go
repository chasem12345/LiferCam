// Package sun works out sunrise, sunset and solar noon for a place, with no
// network and no other data.
//
// The equations are those of NOAA's Solar Calculator
// (https://gml.noaa.gov/grad/solcalc/, NOAA Global Monitoring Laboratory): its
// calculation details page, https://gml.noaa.gov/grad/solcalc/calcdetails.html,
// says they come from Jean Meeus, Astronomical Algorithms, and the functions
// followed here are those of https://gml.noaa.gov/grad/solcalc/main.js. Sunrise
// and sunset are when the centre of the sun is 90.833 degrees from overhead,
// which allows for the air bending the light and for the size of the sun. NOAA
// also publishes shorter equations (solareqns.PDF); they are not used, being
// some 3 minutes out around the equinoxes.
//
// NOAA says its results are to about a minute between 72 degrees north and
// south, and to about 10 minutes beyond that.
package sun

import (
	"math"
	"time"
)

// Kind says whether the sun rises and sets on a day.
type Kind int

// The kinds of day.
const (
	Normal     Kind = iota // it rises and sets
	AlwaysUp               // it does not set
	AlwaysDown             // it does not rise
)

// Day is the sun at one place around one solar noon.
type Day struct {
	Kind Kind
	Noon time.Time
	// Rise and Set are zero unless Kind is Normal.
	Rise, Set time.Time
}

// Length is how long the sun is up.
func (d Day) Length() time.Duration {
	switch d.Kind {
	case AlwaysUp:
		return 24 * time.Hour
	case AlwaysDown:
		return 0
	}
	return d.Set.Sub(d.Rise)
}

const zenith = 90.833 // degrees

func rad(deg float64) float64 { return deg * math.Pi / 180 }

// position is the equation of time in minutes and the sun's declination in
// radians at an instant.
func position(at time.Time) (eqtime, decl float64) {
	// Julian centuries since noon on 1 January 2000.
	t := (float64(at.Unix())/86400 + 2440587.5 - 2451545) / 36525
	meanLong := rad(math.Mod(280.46646+t*(36000.76983+t*0.0003032), 360))
	anomaly := rad(357.52911 + t*(35999.05029-0.0001537*t))
	eccentricity := 0.016708634 - t*(0.000042037+0.0000001267*t)
	centre := math.Sin(anomaly)*(1.914602-t*(0.004817+0.000014*t)) +
		math.Sin(2*anomaly)*(0.019993-0.000101*t) + math.Sin(3*anomaly)*0.000289
	omega := rad(125.04 - 1934.136*t)
	apparentLong := meanLong + rad(centre-0.00569-0.00478*math.Sin(omega))
	seconds := 21.448 - t*(46.8150+t*(0.00059-t*0.001813))
	obliquity := rad(23 + (26+seconds/60)/60 + 0.00256*math.Cos(omega))
	decl = math.Asin(math.Sin(obliquity) * math.Sin(apparentLong))
	y := math.Tan(obliquity / 2)
	y *= y
	e := eccentricity
	etime := y*math.Sin(2*meanLong) - 2*e*math.Sin(anomaly) + 4*e*y*math.Sin(anomaly)*math.Cos(2*meanLong) -
		0.5*y*y*math.Sin(4*meanLong) - 1.25*e*e*math.Sin(2*anomaly)
	return 4 * etime * 180 / math.Pi, decl
}

func minutes(m float64) time.Duration { return time.Duration(m * float64(time.Minute)) }

// hourAngle is the hour angle of sunrise in degrees; kind is not Normal when
// the sun stays above or below the horizon.
func hourAngle(lat, decl float64) (deg float64, kind Kind) {
	c := math.Cos(rad(zenith))/(math.Cos(rad(lat))*math.Cos(decl)) - math.Tan(rad(lat))*math.Tan(decl)
	switch {
	case c > 1:
		return 0, AlwaysDown
	case c < -1:
		return 0, AlwaysUp
	}
	return math.Acos(c) * 180 / math.Pi, Normal
}

// On is the sun around the solar noon nearest to near, which is usually noon
// by the clock of the day asked about. lat is degrees north (-90 to 90) and lon
// degrees east (-180 to 180). The times returned are in near's time zone.
func On(near time.Time, lat, lon float64) Day {
	// At the poles themselves the equations divide by nothing.
	lat = max(-89.9999, min(89.9999, lat))
	u := near.UTC()
	midnight := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	noonAt := func(midnight time.Time) time.Time {
		eq, _ := position(midnight.Add(minutes(720 - 4*lon)))
		return midnight.Add(minutes(720 - 4*lon - eq))
	}
	noon := noonAt(midnight)
	switch d := noon.Sub(near); {
	case d > 12*time.Hour:
		midnight = midnight.AddDate(0, 0, -1)
		noon = noonAt(midnight)
	case d < -12*time.Hour:
		midnight = midnight.AddDate(0, 0, 1)
		noon = noonAt(midnight)
	}
	day := Day{Noon: noon.In(near.Location())}
	eq, decl := position(noon)
	ha, kind := hourAngle(lat, decl)
	if kind != Normal {
		day.Kind = kind
		return day
	}
	// In minutes after midnight UTC, sunrise is 720 - 4*(longitude + ha) - eqtime, with ha positive for
	// sunrise and negative for sunset. The sun moves while the day goes by, so
	// each is worked out again with the position at the first answer.
	event := func(sign float64) time.Time {
		t := midnight.Add(minutes(720 - 4*(lon+sign*ha) - eq))
		eq2, decl2 := position(t)
		if ha2, k := hourAngle(lat, decl2); k == Normal {
			t = midnight.Add(minutes(720 - 4*(lon+sign*ha2) - eq2))
		}
		return t.In(near.Location())
	}
	day.Rise, day.Set = event(1), event(-1)
	return day
}
