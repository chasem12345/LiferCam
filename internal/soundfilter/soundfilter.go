// Package soundfilter cleans up 32 kHz mono sound before it is scored or
// heard: a high-pass, a low-pass and the taking away of steady noise. It works
// on a stream, a piece at a time, and what comes out does not depend on how the
// stream is cut into pieces. Everything is off unless asked for.
//
// The high-pass and low-pass are 4th-order Butterworth filters, each two
// second-order sections of Robert Bristow-Johnson's Audio EQ Cookbook
// (https://www.w3.org/TR/audio-eq-cookbook/). The noise is taken away by
// spectral subtraction (denoise.go).
package soundfilter

import (
	"math"

	"lifercam/internal/config"
)

// Rate is the sound's sample rate.
const Rate = 32_000

// The Q of the two sections of a 4th-order Butterworth filter.
const (
	q1 = 0.5412
	q2 = 1.3066
)

// biquad is one second-order section, in transposed direct form II.
type biquad struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

// section is the cookbook's LPF, or with high its HPF, at f0 Hz.
func section(high bool, f0, q float64) biquad {
	w := 2 * math.Pi * f0 / Rate
	cos := math.Cos(w)
	alpha := math.Sin(w) / (2 * q)
	b0, b1 := (1-cos)/2, 1-cos
	if high {
		b0, b1 = (1+cos)/2, -(1 + cos)
	}
	a0 := 1 + alpha
	return biquad{b0: b0 / a0, b1: b1 / a0, b2: b0 / a0, a1: -2 * cos / a0, a2: (1 - alpha) / a0}
}

func (s *biquad) run(x []float32) {
	z1, z2 := s.z1, s.z2
	for i, v := range x {
		in := float64(v)
		out := s.b0*in + z1
		z1 = s.b1*in - s.a1*out + z2
		z2 = s.b2*in - s.a2*out
		x[i] = float32(out)
	}
	s.z1, s.z2 = z1, z2
}

// Chain is one source's filter with its state. A nil Chain is everything off.
// It is not safe for use from several goroutines.
type Chain struct {
	settings config.SoundFilter
	sections []biquad
	noise    *denoiser
}

// New makes the filter for s, nil when s is all off.
func New(s config.SoundFilter) *Chain {
	if s.Off() {
		return nil
	}
	c := &Chain{settings: s}
	c.Reset()
	return c
}

// Settings is what the chain was made with.
func (c *Chain) Settings() config.SoundFilter {
	if c == nil {
		return config.SoundFilter{}
	}
	return c.settings
}

// Reset forgets the sound so far: what comes next does not join it.
func (c *Chain) Reset() {
	if c == nil {
		return
	}
	s := c.settings
	c.sections, c.noise = c.sections[:0], nil
	if s.HighpassHz > 0 {
		c.sections = append(c.sections, section(true, float64(s.HighpassHz), q1), section(true, float64(s.HighpassHz), q2))
	}
	if s.LowpassHz > 0 {
		c.sections = append(c.sections, section(false, float64(s.LowpassHz), q1), section(false, float64(s.LowpassHz), q2))
	}
	if s.Denoise > 0 {
		c.noise = newDenoiser(s.Denoise)
	}
}

// Apply filters the next samples of the stream in place. With noise taken away
// they come out Delay samples late; as many come out as went in.
func (c *Chain) Apply(x []float32) {
	if c == nil {
		return
	}
	for i := range c.sections {
		c.sections[i].run(x)
	}
	if c.noise != nil {
		c.noise.run(x)
	}
}
