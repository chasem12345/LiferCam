package main

import (
	"context"
	"fmt"
	"io"

	"lifercam/internal/config"
	"lifercam/internal/sound"
)

// noiseTones is how many standing tones the report lists.
const noiseTones = 15

// noise reports what is in a recording's quietest tenth (sound.Noise). The
// file is decoded twice: once for the level of each second, once for the
// spectrum of the quiet ones.
func noise(ctx context.Context, path, filter string, clean config.SoundFilter, out io.Writer) error {
	var levels sound.Levels
	if err := decode(ctx, path, filter, cleaned(clean, func(x []float32) error { levels.Add(x); return nil })); err != nil {
		return err
	}
	n := levels.Noise()
	if err := decode(ctx, path, filter, cleaned(clean, func(x []float32) error { n.Add(x); return nil })); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n", path)
	if filter != "" {
		fmt.Fprintf(out, "filter: %s\n", filter)
	}
	if !clean.Off() {
		fmt.Fprintln(out, cleanLine(clean))
	}
	fmt.Fprintf(out, "%d whole seconds, %d silent (gaps, left out); the quietest %d are measured\n", n.Seconds, n.Silent, n.Quiet)
	fmt.Fprintf(out, "level (dBFS, mean square): quiet seconds up to %.1f, median second %.1f, loudest %.1f\n", n.QuietDB, n.MedianDB, n.LoudDB)
	fmt.Fprintf(out, "\nquiet spectrum, third-octave bands:\n  %9s %9s %9s %8s\n", "from Hz", "centre", "to Hz", "dBFS")
	for _, b := range n.Bands() {
		fmt.Fprintf(out, "  %9.0f %9.0f %9.0f %8.1f\n", b.Low, b.Centre, b.High, b.DB)
	}
	row := func(t sound.Tone) {
		fmt.Fprintf(out, "  %9.1f %8.1f %9.1f %8.0f%%\n", t.Hz, t.DB, t.Above, 100*t.Share)
	}
	head := fmt.Sprintf("  %9s %8s %9s %9s\n", "Hz", "dBFS", "above dB", "in quiet s")
	fmt.Fprintf(out, "\nstanding tones (6 dB or more over the median within 60 Hz), most prominent first:\n%s", head)
	for _, t := range n.Tones(noiseTones) {
		row(t)
	}
	fmt.Fprintf(out, "\nmains hum, 60 Hz and its harmonics (the peak within 4 Hz of each):\n%s", head)
	for k := 1; k <= 16; k++ {
		row(n.Harmonic(float64(60 * k)))
	}
	return nil
}
