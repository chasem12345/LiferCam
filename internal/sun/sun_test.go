package sun

import (
	"testing"
	"time"
)

// The expected times are NOAA's: the calculation functions of its Solar
// Calculator (https://gml.noaa.gov/grad/solcalc/main.js, read 26 Dec 2026)
// run for each place and date. Those for Tulsa were also compared with the US
// Naval Observatory's tables (aa.usno.navy.mil/api/rstt/oneday), which agree
// to the minute.
func TestSunriseAndSunsetAreWithinTwoMinutesOfNOAA(t *testing.T) {
	for _, c := range []struct {
		name      string
		lat, lon  float64
		zone      float64 // hours from UTC
		date      string
		rise, set string
	}{
		{"Tulsa, Oklahoma, winter", 36.154, -95.9928, -6, "2026-12-21", "07:31", "17:13"},
		{"Tulsa, Oklahoma, summer", 36.154, -95.9928, -5, "2026-06-21", "06:07", "20:45"},
		{"Sydney, June", -33.8688, 151.2093, 10, "2026-06-21", "07:00", "16:54"},
		{"Sydney, December", -33.8688, 151.2093, 11, "2026-12-21", "05:41", "20:05"},
		{"London, March equinox", 51.5074, -0.1278, 0, "2026-03-20", "06:03", "18:14"},
		{"Kiritimati, 14 hours ahead at 157 west", 1.87, -157.36, 14, "2026-09-01", "06:25", "18:34"},
		{"Anchorage, December", 61.2181, -149.9003, -9, "2026-12-21", "10:14", "15:41"},
	} {
		loc := time.FixedZone("z", int(c.zone*3600))
		noon, err := time.ParseInLocation("2006-01-02 15:04", c.date+" 12:00", loc)
		if err != nil {
			t.Fatal(err)
		}
		d := On(noon, c.lat, c.lon)
		if d.Kind != Normal {
			t.Errorf("%s: kind %d", c.name, d.Kind)
			continue
		}
		for _, e := range []struct {
			what string
			got  time.Time
			want string
		}{{"rise", d.Rise, c.rise}, {"set", d.Set, c.set}} {
			want, err := time.ParseInLocation("2006-01-02 15:04", c.date+" "+e.want, loc)
			if err != nil {
				t.Fatal(err)
			}
			if off := e.got.Sub(want); off.Abs() > 2*time.Minute {
				t.Errorf("%s %s: got %s, NOAA %s", c.name, e.what, e.got.Format("2006-01-02 15:04:05"), e.want)
			}
		}
	}
}

// NOAA's calculator gives no sunrise or sunset at Longyearbyen on either date.
func TestAPolarDayAndNightHaveNoSunriseOrSunset(t *testing.T) {
	for _, c := range []struct {
		date string
		kind Kind
		up   time.Duration
	}{{"2026-12-21", AlwaysDown, 0}, {"2026-06-21", AlwaysUp, 24 * time.Hour}} {
		noon, _ := time.Parse("2006-01-02 15:04", c.date+" 12:00")
		d := On(noon, 78.2232, 15.6267)
		if d.Kind != c.kind || !d.Rise.IsZero() || !d.Set.IsZero() || d.Length() != c.up {
			t.Errorf("%s: %+v", c.date, d)
		}
	}
}

func TestThePolesAndTheDateLineDoNotBreakIt(t *testing.T) {
	noon := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	for _, lat := range []float64{-90, -89.99, 0, 89.99, 90} {
		for _, lon := range []float64{-180, 0, 180} {
			d := On(noon, lat, lon)
			if d.Noon.Sub(noon).Abs() > 13*time.Hour || d.Length() < 0 || d.Length() > 24*time.Hour {
				t.Errorf("%v %v: %+v", lat, lon, d)
			}
		}
	}
}
