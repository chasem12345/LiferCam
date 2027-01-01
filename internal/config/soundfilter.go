package config

// The clean-up filter of one camera's or microphone's sound
// (internal/soundfilter). Every part is off unless the owner chooses it.

import (
	"errors"
	"slices"
)

// SoundFilter is the "soundFilter" key of a camera or microphone. The zero
// value is everything off.
type SoundFilter struct {
	// HighpassHz takes away what is below this frequency, 0 for nothing.
	HighpassHz int `json:"highpassHz,omitempty"`
	// LowpassHz takes away what is above this frequency, 0 for nothing.
	LowpassHz int `json:"lowpassHz,omitempty"`
	// Denoise takes away steady noise: 0 off, 1 light, 2 medium, 3 strong.
	Denoise int `json:"denoise,omitempty"`
}

// The values the page offers, 0 first.
var (
	HighpassChoices = []int{0, 100, 150, 200, 300, 500, 800}
	LowpassChoices  = []int{0, 8000, 10000, 12000}
	DenoiseChoices  = []int{0, 1, 2, 3}
)

// Off says whether the filter does nothing.
func (f SoundFilter) Off() bool { return f == SoundFilter{} }

// Check refuses values no filter should have. A file written by hand may hold
// another frequency than the page offers, within these bounds.
func (f SoundFilter) Check() error {
	switch {
	case !slices.Contains(HighpassChoices, f.HighpassHz) && (f.HighpassHz < 20 || f.HighpassHz > 2000):
		return errors.New("highpassHz must be 0 or from 20 to 2000")
	case !slices.Contains(LowpassChoices, f.LowpassHz) && (f.LowpassHz < 2000 || f.LowpassHz > 15000):
		return errors.New("lowpassHz must be 0 or from 2000 to 15000")
	case !slices.Contains(DenoiseChoices, f.Denoise):
		return errors.New("denoise must be 0, 1, 2 or 3")
	}
	return nil
}
