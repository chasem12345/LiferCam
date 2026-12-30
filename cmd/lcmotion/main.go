// Command lcmotion runs only the motion check over recordings and says how
// often it fired. It is a tuning tool: the motion check decides when the bird
// finder runs, so a check that fires all the time costs the whole processor,
// and one that is too deaf misses birds.
//
//	lcmotion [-fps 5] [-noise-k 4] [-threshold 12] [-every 30] [-map out.pgm] file...
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"lifercam/internal/capture"
	"lifercam/internal/core"
	"lifercam/internal/motion"
)

// span collects what the frames of one stretch showed.
type span struct {
	frames, moving, global, regions int
	raised, frac                    []float64
}

func (s *span) add(r motion.Result) {
	s.frames++
	if r.Warmup {
		return
	}
	if r.Moving {
		s.moving++
	}
	if r.Global {
		s.global++
	}
	s.regions += len(r.Regions)
	s.raised = append(s.raised, r.Raised)
	s.frac = append(s.frac, r.Fraction)
}

func mid(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	return c[len(c)/2]
}

func (s *span) line(label string) string {
	if s.frames == 0 {
		return label + ": no frames"
	}
	return fmt.Sprintf("%s: %d frames, moving on %.1f%%, whole-picture changes %d, regions a frame %.2f, cells held to a higher bar %.2f%%, changed cells %.2f%%",
		label, s.frames, 100*float64(s.moving)/float64(s.frames), s.global,
		float64(s.regions)/float64(s.frames), 100*mid(s.raised), 100*mid(s.frac))
}

func main() {
	fps := flag.Float64("fps", 5, "frames a second to look at")
	noiseK := flag.Float64("noise-k", 0, "motion.Options.NoiseK (0 = default, below zero = off)")
	threshold := flag.Float64("threshold", 0, "motion.Options.Threshold (0 = default)")
	every := flag.Float64("every", 30, "seconds of recording per report line")
	mapPath := flag.String("map", "", "write a picture (PGM) of where motion was reported: white = most often")
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx := context.Background()
	det := motion.New(motion.Options{NoiseK: *noiseK, Threshold: *threshold})
	var all span
	var heat []int
	var heatW, heatH int
	began := time.Now()
	for _, f := range flag.Args() {
		src, err := capture.Open(ctx, capture.Options{Camera: "lcmotion", File: f, FPS: *fps})
		if err != nil {
			fmt.Fprintln(os.Stderr, "lcmotion:", err)
			os.Exit(1)
		}
		var cur span
		var first time.Time
		n := 0
		for fr := range src.Frames() {
			if first.IsZero() {
				first = fr.Time
			}
			r := det.Update(fr.Det, fr.Scale, fr.W, fr.H)
			cur.add(r)
			all.add(r)
			if *mapPath != "" {
				if heat == nil {
					heatW, heatH = core.DetSize/4, core.DetSize/4
					heat = make([]int, heatW*heatH)
				}
				for _, b := range r.Regions {
					x0, y0 := int(b[0]*fr.Scale)/4, int(b[1]*fr.Scale)/4
					x1, y1 := int(b[2]*fr.Scale)/4, int(b[3]*fr.Scale)/4
					for y := max(y0, 0); y <= min(y1, heatH-1); y++ {
						for x := max(x0, 0); x <= min(x1, heatW-1); x++ {
							heat[y*heatW+x]++
						}
					}
				}
			}
			at := fr.Time.Sub(first).Seconds()
			fr.Release()
			if at >= float64(n+1)**every {
				fmt.Println(cur.line(fmt.Sprintf("  %5.0f s", float64(n)**every)))
				cur = span{}
				n++
			}
		}
		if cur.frames > 0 {
			fmt.Println(cur.line(fmt.Sprintf("  %5.0f s", float64(n)**every)))
		}
		if err := src.Err(); err != nil {
			fmt.Fprintln(os.Stderr, "lcmotion:", err)
		}
		src.Close()
	}
	fmt.Println(all.line("all"))
	fmt.Printf("took %s\n", time.Since(began).Round(time.Millisecond))
	if *mapPath != "" && heat != nil {
		top := 1
		for _, v := range heat {
			top = max(top, v)
		}
		out := []byte(fmt.Sprintf("P5\n%d %d\n255\n", heatW, heatH))
		for _, v := range heat {
			out = append(out, byte(255*v/top))
		}
		if err := os.WriteFile(*mapPath, out, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "lcmotion:", err)
			os.Exit(1)
		}
	}
}
