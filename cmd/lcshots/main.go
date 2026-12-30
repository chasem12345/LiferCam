// Command lcshots is a bench tool: it names the saved pictures of a run's
// sightings again, with some of the pictures left out, to measure a rule
// about which pictures should be used for naming before the rule is built.
//
//	lcshots -data DIR -models DIR -names FILE -counts FILE [-species FILE] [-run ID] [-blown 0.15] [-threads N]
//
// It reads the run's database (read only) and the pictures under DIR/media.
// For every sighting that was in a visit it prints one line per picture
// ("pic") and, when a variant would use other pictures than the run did, one
// line per variant ("name"), tab separated:
//
//	pic   track  n  score  quality  blown  file
//	name  track  time  stored species  stored p  variant  pictures  species  p  second species  second p
//
// Variants: "base" (what the run used: every picture the large stream showed a
// bird in, score 0.2 or more), "clear" (only the pictures with a score of 0.5
// or more, when there is one and a weaker one too), "noblown" (base without
// the pictures whose middle is burnt out, when one is left), and "both".
// The saved pictures are JPEGs, so "base" is not bit for bit what the run saw;
// compare variants with "base", not with the stored name.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"lifercam/internal/birdid"
)

type shot struct {
	n       int
	score   float64
	quality float64
	frameW  int
	file    string
	img     *image.RGBA
	blown   float64
}

func main() {
	data := flag.String("data", "", "data folder of the run (holds lifercam.db and media)")
	models := flag.String("models", "", "folder with the model files")
	namesFile := flag.String("names", "", "names file (bird_names_v2026.json)")
	speciesFile := flag.String("species", "", "species list file; empty allows every species")
	countsFile := flag.String("counts", "", "region-counts answer the run used")
	runID := flag.String("run", "", "run id; empty takes the newest")
	blown := flag.Float64("blown", 0.15, "a picture is burnt out when this share of its middle is at full white")
	threads := flag.Int("threads", birdid.DefaultThreads(), "threads one model run may use")
	picsOnly := flag.Bool("pics", false, "print only the picture lines (no naming)")
	flag.Parse()
	if *data == "" || *models == "" || *namesFile == "" {
		fmt.Fprintln(os.Stderr, "usage: lcshots -data DIR -models DIR -names FILE -counts FILE [-species FILE] [-run ID] [-blown 0.15] [-pics]")
		os.Exit(2)
	}
	if err := run(*data, *models, *namesFile, *speciesFile, *countsFile, *runID, *blown, *threads, *picsOnly); err != nil {
		fmt.Fprintln(os.Stderr, "lcshots:", err)
		os.Exit(1)
	}
}

func run(data, modelsDir, namesFile, speciesFile, countsFile, runID string, blownMin float64, threads int, picsOnly bool) error {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data, "lifercam.db")+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if runID == "" {
		if err := db.QueryRow(`SELECT id FROM runs ORDER BY started_ms DESC LIMIT 1`).Scan(&runID); err != nil {
			return fmt.Errorf("no run in %s: %w", data, err)
		}
	}
	names, err := birdid.ReadNames(namesFile)
	if err != nil {
		return err
	}
	label := func(id string) string {
		if id == "" {
			return "-"
		}
		if c := names.Common(id); c != "" {
			return c
		}
		return id
	}

	var m *birdid.Model
	var place *birdid.Place
	if !picsOnly {
		opts := birdid.DefaultOptions()
		opts.Threads = max(threads, 1)
		if m, err = birdid.LoadModel(modelsDir, opts); err != nil {
			return err
		}
		defer m.Close()
		var ids []string
		if speciesFile != "" {
			if ids, err = birdid.ReadSpeciesList(speciesFile); err != nil {
				return err
			}
		}
		var counts *birdid.Counts
		if countsFile != "" {
			if counts, err = birdid.ReadCounts(countsFile); err != nil {
				return err
			}
		}
		if place, err = birdid.NewPlace(m.Labels, counts, ids, names); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "place:", place.Describe())
	}

	type track struct {
		id      int64
		start   int64
		species string
		p       float64
	}
	rows, err := db.Query(`SELECT id, start_ms, species, p FROM tracks WHERE run=? AND note='' AND visit_id IS NOT NULL ORDER BY start_ms, id`, runID)
	if err != nil {
		return err
	}
	var tracks []track
	for rows.Next() {
		var t track
		if err := rows.Scan(&t.id, &t.start, &t.species, &t.p); err != nil {
			rows.Close()
			return err
		}
		tracks = append(tracks, t)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "run", runID, "sightings", len(tracks))

	ctx := context.Background()
	for _, t := range tracks {
		srows, err := db.Query(`SELECT n, score, quality, frame_w, file FROM shots WHERE run=? AND track_id=? ORDER BY n`, runID, t.id)
		if err != nil {
			return err
		}
		var shots []*shot
		for srows.Next() {
			s := &shot{}
			if err := srows.Scan(&s.n, &s.score, &s.quality, &s.frameW, &s.file); err != nil {
				srows.Close()
				return err
			}
			shots = append(shots, s)
		}
		if err := srows.Close(); err != nil {
			return err
		}
		// Only sightings whose pictures all came from the large stream: there
		// the saved score is the second look's.
		large := len(shots) > 0
		for _, s := range shots {
			if s.frameW < 1920 {
				large = false
			}
		}
		if !large {
			continue
		}
		for _, s := range shots {
			img, err := load(filepath.Join(data, "media", filepath.FromSlash(s.file)))
			if err != nil {
				return err
			}
			s.img, s.blown = img, burnt(img)
			fmt.Printf("pic\t%d\t%d\t%.2f\t%.2f\t%.3f\t%s\n", t.id, s.n, s.score, s.quality, s.blown, s.file)
		}
		if picsOnly {
			continue
		}
		var base, clear, noblown, both []*shot
		for _, s := range shots {
			if s.score < 0.2 {
				continue
			}
			base = append(base, s)
			if s.score >= 0.5 {
				clear = append(clear, s)
			}
			if s.blown < blownMin {
				noblown = append(noblown, s)
				if s.score >= 0.5 {
					both = append(both, s)
				}
			}
		}
		if len(base) == 0 {
			continue
		}
		variants := []struct {
			name string
			set  []*shot
		}{{"clear", clear}, {"noblown", noblown}, {"both", both}}
		differs := false
		for _, v := range variants {
			if len(v.set) > 0 && len(v.set) != len(base) {
				differs = true
			}
		}
		if !differs {
			continue
		}
		when := time.UnixMilli(t.start).Format("15:04:05")
		say := func(variant string, set []*shot) error {
			crops := make([]*image.RGBA, len(set))
			var ns []string
			for i, s := range set {
				crops[i] = s.img
				ns = append(ns, fmt.Sprint(s.n))
			}
			res, err := m.NameCropsPlace(ctx, crops, place, 5)
			if err != nil {
				return err
			}
			var c1, c2 birdidCand
			if len(res.Candidates) > 0 {
				c1 = birdidCand{res.Candidates[0].ID, res.Candidates[0].P}
			}
			if len(res.Candidates) > 1 {
				c2 = birdidCand{res.Candidates[1].ID, res.Candidates[1].P}
			}
			fmt.Printf("name\t%d\t%s\t%s\t%.2f\t%s\t%s\t%s\t%.4f\t%s\t%.4f\n", t.id, when, label(t.species), t.p, variant,
				strings.Join(ns, ","), label(c1.id), c1.p, label(c2.id), c2.p)
			return nil
		}
		if err := say("base", base); err != nil {
			return err
		}
		for _, v := range variants {
			if len(v.set) > 0 && len(v.set) != len(base) {
				if err := say(v.name, v.set); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type birdidCand struct {
	id string
	p  float64
}

func load(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be decoded: %w", path, err)
	}
	img := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	return img, nil
}

// burnt is the share of the picture's middle (the central half of each side,
// where the bird is) whose pixels are at full white in all three colours.
func burnt(img *image.RGBA) float64 {
	b := img.Bounds()
	x0, x1 := b.Min.X+b.Dx()/4, b.Max.X-b.Dx()/4
	y0, y1 := b.Min.Y+b.Dy()/4, b.Max.Y-b.Dy()/4
	n, white := 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			n++
			if img.Pix[i] >= 250 && img.Pix[i+1] >= 250 && img.Pix[i+2] >= 250 {
				white++
			}
		}
	}
	if n == 0 {
		return 0
	}
	return float64(white) / float64(n)
}
