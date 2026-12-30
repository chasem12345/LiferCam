// Command middles makes internal/middle/middles.tsv: the middle of every
// country and state the place pack can hold, used for sunrise and sunset when
// the owner has typed no exact location.
//
// The source is Natural Earth, which is in the public domain
// (https://www.naturalearthdata.com/about/terms-of-use/), as GeoJSON from the
// project's repository, https://github.com/nvkelso/natural-earth-vector (the
// table was made from tag v5.1.2), folder geojson:
//
//	ne_10m_admin_0_countries.geojson        the countries
//	ne_10m_admin_0_map_units.geojson        England, Northern Ireland, Scotland, Wales
//	ne_10m_admin_1_states_provinces.geojson the states of the US, Canada and Mexico
//
//	go run ./tools/middles -countries FILE -units FILE -states FILE -out internal/middle/middles.tsv
//
// The middle of an area is the centre of area of its largest piece: of the
// United States that is the 48 joined states, of Michigan the lower peninsula,
// of Hawaii the Big Island. An area far from that piece gets times some minutes
// out, which typing the exact location puts right.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"strings"

	"lifercam/internal/birdid"
)

type feature struct {
	Properties map[string]any
	Geometry   struct {
		Type        string
		Coordinates json.RawMessage
	}
}

type ring [][]float64 // longitude, latitude

// polygons returns the outer ring of each piece of a feature.
func polygons(f feature) ([]ring, error) {
	var many [][]ring
	switch f.Geometry.Type {
	case "Polygon":
		var one []ring
		if err := json.Unmarshal(f.Geometry.Coordinates, &one); err != nil {
			return nil, err
		}
		many = [][]ring{one}
	case "MultiPolygon":
		if err := json.Unmarshal(f.Geometry.Coordinates, &many); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("a shape of type %q", f.Geometry.Type)
	}
	var out []ring
	for _, p := range many {
		if len(p) > 0 {
			out = append(out, p[0])
		}
	}
	return out, nil
}

// centre is the centre of area of a ring, on the flat map, and its area in
// square degrees of latitude.
func centre(r ring) (lon, lat, area float64) {
	var a, x, y float64
	// Measured from the first point, so that the small differences are not
	// lost among large numbers.
	x0, y0 := r[0][0], r[0][1]
	for i := range r {
		p, q := r[i], r[(i+1)%len(r)]
		px, py, qx, qy := p[0]-x0, p[1]-y0, q[0]-x0, q[1]-y0
		cross := px*qy - qx*py
		a += cross
		x += (px + qx) * cross
		y += (py + qy) * cross
	}
	if a == 0 {
		return x0, y0, 0
	}
	lon, lat = x0+x/(3*a), y0+y/(3*a)
	return lon, lat, math.Abs(a/2) * math.Cos(lat*math.Pi/180)
}

// read gathers the pieces of the features of a file by the code that code
// gives each, leaving out those it gives "".
func read(path string, code func(map[string]any) string, into map[string][]ring) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc struct{ Features []feature }
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, f := range doc.Features {
		c := code(f.Properties)
		if c == "" {
			continue
		}
		p, err := polygons(f)
		if err != nil {
			return fmt.Errorf("%s, %s: %w", path, c, err)
		}
		into[c] = append(into[c], p...)
	}
	return nil
}

func text(p map[string]any, key string) string { s, _ := p[key].(string); return s }

func countryCode(p map[string]any) string { return text(p, "ISO_A2_EH") }

func unitCode(p map[string]any) string {
	switch su := text(p, "SU_A3"); su {
	case "ENG", "NIR", "SCT", "WLS":
		return "GB-" + su
	}
	return ""
}

// stateCode: Natural Earth still writes Mexico City as MX-DIF, its code until
// 2016.
func stateCode(p map[string]any) string {
	c := text(p, "iso_3166_2")
	if c == "MX-DIF" {
		return "MX-CMX"
	}
	return c
}

// table writes one line for each covered area, in the program's own order, and
// fails when any has no shape.
func table(shapes map[string][]ring) (string, error) {
	var b strings.Builder
	b.WriteString("# code\tlatitude\tlongitude. Made by tools/middles from Natural Earth (public domain).\n")
	var missing []string
	for _, p := range birdid.CoveredPlaces() {
		code := p.State
		if code == "" {
			code = p.Country
		}
		var lon, lat, best float64
		for _, r := range shapes[code] {
			if len(r) < 3 {
				continue
			}
			if x, y, a := centre(r); a > best {
				lon, lat, best = x, y, a
			}
		}
		if best == 0 {
			missing = append(missing, code)
			continue
		}
		fmt.Fprintf(&b, "%s\t%.2f\t%.2f\n", code, lat, lon)
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("no shape for %s", strings.Join(missing, ", "))
	}
	return b.String(), nil
}

func run(countries, units, states, out string) error {
	shapes := map[string][]ring{}
	for _, f := range []struct {
		path string
		code func(map[string]any) string
	}{{countries, countryCode}, {units, unitCode}, {states, stateCode}} {
		if err := read(f.path, f.code, shapes); err != nil {
			return err
		}
	}
	t, err := table(shapes)
	if err != nil {
		return err
	}
	return os.WriteFile(out, []byte(t), 0o644)
}

func main() {
	countries := flag.String("countries", "", "ne_10m_admin_0_countries.geojson")
	units := flag.String("units", "", "ne_10m_admin_0_map_units.geojson")
	states := flag.String("states", "", "ne_10m_admin_1_states_provinces.geojson")
	out := flag.String("out", "internal/middle/middles.tsv", "the table to write")
	flag.Parse()
	if *countries == "" || *units == "" || *states == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*countries, *units, *states, *out); err != nil {
		fmt.Fprintln(os.Stderr, "middles:", err)
		os.Exit(1)
	}
}
