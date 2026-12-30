package config

// The optional exact location of the feeder, typed by the owner on the
// Settings page and used for sunrise and sunset only. It is kept in the
// settings file, never sent anywhere and never written to a log or an error.

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Location is latitude and longitude in decimal degrees, north and east
// positive; both are nil when the owner typed none.
type Location struct {
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

var (
	errOneOfTwo  = errors.New("Give both the latitude and the longitude, or leave both empty.")
	errLatitude  = errors.New("The latitude is a number from -90 to 90, like 36.154. North is plain, south has a minus sign.")
	errLongitude = errors.New("The longitude is a number from -180 to 180, like -95.992. East is plain, west has a minus sign.")
)

// Check says what is wrong with a location, in words that do not quote it.
func (l Location) Check() error {
	switch {
	case (l.Latitude == nil) != (l.Longitude == nil):
		return errOneOfTwo
	case l.Latitude == nil:
		return nil
	// Written this way round, "not a number" is refused too.
	case !(*l.Latitude >= -90 && *l.Latitude <= 90):
		return errLatitude
	case !(*l.Longitude >= -180 && *l.Longitude <= 180):
		return errLongitude
	}
	return nil
}

// Plain decimal degrees: no exponent, no degree sign, no letters.
var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)

// ParseLocation reads what was typed. Two empty boxes are no location.
func ParseLocation(latitude, longitude string) (Location, error) {
	var l Location
	for _, f := range []struct {
		text  string
		into  **float64
		wrong error
	}{{latitude, &l.Latitude, errLatitude}, {longitude, &l.Longitude, errLongitude}} {
		text := strings.TrimSpace(f.text)
		if text == "" {
			continue
		}
		v, err := strconv.ParseFloat(text, 64)
		if !decimal.MatchString(text) || err != nil {
			return Location{}, f.wrong
		}
		*f.into = &v
	}
	if err := l.Check(); err != nil {
		return Location{}, err
	}
	return l, nil
}
