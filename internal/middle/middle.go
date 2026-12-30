// Package middle knows the middle of every country and state the place pack can
// hold, for sunrise and sunset when the owner has typed no exact location.
//
// The table is made by tools/middles from Natural Earth, which is in the public
// domain (internal/notices/texts/natural-earth-NOTICE.txt).
package middle

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
)

//go:embed middles.tsv
var packed string

type point struct{ lat, lon float64 }

var points = sync.OnceValue(func() map[string]point {
	m := map[string]point{}
	for _, line := range strings.Split(packed, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) != 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[1], 64)
		lon, err2 := strconv.ParseFloat(f[2], 64)
		if err1 == nil && err2 == nil {
			m[f[0]] = point{lat, lon}
		}
	}
	return m
})

// Of is the middle of a state ("US-OK"), or with code a country's two letters
// of a country; ok is false for a code that is not in the table.
func Of(code string) (lat, lon float64, ok bool) {
	p, ok := points()[code]
	return p.lat, p.lon, ok
}
