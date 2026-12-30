// Command lcname finds the bird in each picture it is given and names it. It
// is the smallest program that uses LiferCam's finder and namer, and the
// speed test for them on a given machine.
//
//	lcname -models DIR -species FILE -names FILE [-counts FILE] [-threads N] [-bench N] photo.jpg ...
//
// For each picture it prints the box, the finder's score, the five likeliest
// species by common name and the milliseconds the finder and the namer took.
// With -bench N it then runs the finder and the namer N times each on the
// first picture and prints the median and best time of each.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"slices"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/core"
)

func main() {
	models := flag.String("models", "", "folder with the model files (yolox_s.onnx, bioclip2_*)")
	speciesFile := flag.String("species", "", "species list file (species-us.json); empty allows every species")
	namesFile := flag.String("names", "", "names file (bird_names_v2026.json)")
	countsFile := flag.String("counts", "", "region-counts answer from LiferList (a saved country/state and month); masks and weights the names")
	threads := flag.Int("threads", birdid.DefaultThreads(), "threads one model run may use")
	bench := flag.Int("bench", 0, "run the finder and the namer this many times on the first picture")
	flag.Parse()
	if *models == "" || *namesFile == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: lcname -models DIR -species FILE -names FILE [-counts FILE] [-threads N] [-bench N] photo.jpg ...")
		os.Exit(2)
	}
	if err := run(*models, *speciesFile, *namesFile, *countsFile, *threads, *bench, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "lcname:", err)
		os.Exit(1)
	}
}

func run(modelsDir, speciesFile, namesFile, countsFile string, threads, bench int, photos []string) error {
	names, err := birdid.ReadNames(namesFile)
	if err != nil {
		return err
	}
	opts := birdid.DefaultOptions()
	opts.Threads = max(threads, 1)
	m, err := birdid.LoadModel(modelsDir, opts)
	if err != nil {
		return err
	}
	defer m.Close()
	fmt.Printf("models loaded: labels %v, finder %v, namer %v; %d thread(s)\n",
		ms(m.LoadLabels), ms(m.LoadDetector), ms(m.LoadEmbedder), opts.Threads)

	var speciesIDs []string
	if speciesFile != "" {
		ids, err := birdid.ReadSpeciesList(speciesFile)
		if err != nil {
			return err
		}
		speciesIDs = ids
	}
	var counts *birdid.Counts
	if countsFile != "" {
		if counts, err = birdid.ReadCounts(countsFile); err != nil {
			return err
		}
	}
	place, err := birdid.NewPlace(m.Labels, counts, speciesIDs, names)
	if err != nil {
		return err
	}
	if speciesFile != "" {
		fmt.Printf("species list: %d allowed, %d not in the model's labels\n", place.Allowed().Len(), place.Unknown)
	}
	if counts != nil {
		fmt.Printf("counts: %s\n", place.Describe())
	}

	ctx := context.Background()
	var first *prepared
	for _, path := range photos {
		img, err := loadPicture(path)
		if err != nil {
			fmt.Printf("%s: %v\n", path, err)
			continue
		}
		p, err := prepare(img)
		if err != nil {
			return err
		}
		fmt.Printf("\n%s (%dx%d)\n", path, p.w, p.h)

		t := time.Now()
		dets, err := m.DetectDet(ctx, p.det, p.scale)
		if err != nil {
			return err
		}
		finder := time.Since(t)
		pick, ok := birdid.PickBox(dets, p.w, p.h, birdid.BoxMin)
		if !ok {
			fmt.Printf("  no bird found (%d boxes at or above %.2f); finder %.1f ms\n", len(dets), birdid.BoxMin, ms(finder))
			continue
		}
		crop := birdid.CutSquare(img, birdid.SquareCropRect(pick.Box, p.w, p.h))
		t = time.Now()
		res, err := m.NameCropsPlace(ctx, []*image.RGBA{crop}, place, 5)
		if err != nil {
			return err
		}
		namer := time.Since(t)
		fmt.Printf("  box %.0f,%.0f to %.0f,%.0f  finder score %.3f  (%d birds found)\n",
			pick.Box[0], pick.Box[1], pick.Box[2], pick.Box[3], pick.Score, len(dets))
		for i, c := range res.Candidates {
			fmt.Printf("  %d. %-32s %6.2f%%  %s\n", i+1, label(names, c.ID), c.P*100, names.Scientific(c.ID))
		}
		fmt.Printf("  finder %.1f ms, namer %.1f ms (classifier %.1f ms)\n", ms(finder), ms(namer), ms(res.Took))
		if first == nil {
			first = &prepared{w: p.w, h: p.h, det: p.det, scale: p.scale, crop: crop}
		}
	}

	if bench > 0 && first != nil {
		return runBench(ctx, m, place, first, bench)
	}
	return nil
}

func label(n *birdid.Names, id string) string {
	if c := n.Common(id); c != "" {
		return c
	}
	return id
}

// prepared is a picture made ready the way the camera reader makes a frame:
// the finder picture and its scale.
type prepared struct {
	w, h  int
	det   []byte
	scale float64
	crop  *image.RGBA
}

// prepare builds the finder picture of img (blue green red bytes, letterboxed)
// as core.Frame carries it.
func prepare(img *image.RGBA) (*prepared, error) {
	b := img.Bounds()
	planes, r := birdid.Letterbox(img, nil)
	const plane = core.DetSize * core.DetSize
	det := make([]byte, 3*plane)
	for i := 0; i < plane; i++ {
		det[i*3], det[i*3+1], det[i*3+2] = byte(planes[i]), byte(planes[plane+i]), byte(planes[2*plane+i])
	}
	return &prepared{w: b.Dx(), h: b.Dy(), det: det, scale: r}, nil
}

func runBench(ctx context.Context, m *birdid.Model, place *birdid.Place, p *prepared, n int) error {
	// One run of each first, so neither is timed cold.
	if _, err := m.DetectDet(ctx, p.det, p.scale); err != nil {
		return err
	}
	if _, err := m.NameCropsPlace(ctx, []*image.RGBA{p.crop}, place, 5); err != nil {
		return err
	}
	var finder, namer []time.Duration
	for i := 0; i < n; i++ {
		t := time.Now()
		if _, err := m.DetectDet(ctx, p.det, p.scale); err != nil {
			return err
		}
		finder = append(finder, time.Since(t))
	}
	for i := 0; i < n; i++ {
		t := time.Now()
		if _, err := m.NameCropsPlace(ctx, []*image.RGBA{p.crop}, place, 5); err != nil {
			return err
		}
		namer = append(namer, time.Since(t))
	}
	fmt.Printf("\nbench, %d runs each on the first picture (finder on its ready-made 640x640 picture; namer on one crop of %dx%d, resize to match included):\n",
		n, p.crop.Bounds().Dx(), p.crop.Bounds().Dy())
	fmt.Printf("  finder: median %.1f ms, best %.1f ms\n", ms(median(finder)), ms(slices.Min(finder)))
	fmt.Printf("  namer:  median %.1f ms, best %.1f ms\n", ms(median(namer)), ms(slices.Min(namer)))
	return nil
}

func median(d []time.Duration) time.Duration {
	c := slices.Clone(d)
	slices.Sort(c)
	return c[len(c)/2]
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// loadPicture decodes a jpeg, png or (to use the reference pictures) P6 ppm
// file into an RGBA picture.
func loadPicture(path string) (*image.RGBA, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, []byte("P6")) {
		return readPPM(raw)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("cannot decode: %w", err)
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	return img, nil
}

func readPPM(raw []byte) (*image.RGBA, error) {
	var w, h, maxv int
	if _, err := fmt.Sscanf(string(raw[:min(len(raw), 64)]), "P6\n%d %d\n%d", &w, &h, &maxv); err != nil || maxv != 255 {
		return nil, fmt.Errorf("not an 8-bit P6 file")
	}
	n := len(fmt.Sprintf("P6\n%d %d\n255\n", w, h))
	if len(raw) < n+w*h*3 {
		return nil, fmt.Errorf("ppm file is cut short")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	px := raw[n:]
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = px[i*3], px[i*3+1], px[i*3+2], 255
	}
	return img, nil
}
