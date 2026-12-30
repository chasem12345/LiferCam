package sound

// Measuring a recording's noise, for the bench: what is in the sound when
// nothing much is happening. The quietest tenth of the recording, second by
// second, is averaged into a spectrum; its bands and its standing tones (mains
// hum, a fan or electronics whine) are what a clean-up filter would have to
// remove.

import (
	"cmp"
	"math"
	"math/cmplx"
	"slices"
)

const (
	// noiseBlock is the stretch whose level ranks it: one second.
	noiseBlock = SampleRate
	// noiseFFT gives bins of 1.95 Hz: enough to tell hum's harmonics apart.
	noiseFFT = 16384
	noiseBin = float64(SampleRate) / noiseFFT
	// noiseSilent: a second quieter than this (mean square, -100 dBFS) is a
	// gap in the recording, not the microphone's noise.
	noiseSilent = 1e-10
	// quietShare is the share of the seconds taken as quiet.
	quietShare = 0.1
	// toneRange and toneProminence: a tone is a peak this many dB above the
	// median of the spectrum within this many Hz of it.
	toneRange      = 60.0
	toneProminence = 6.0
)

// Levels is the first pass over a recording: each second's mean square.
type Levels struct {
	power []float64
	part  []float64
}

// Add takes the next samples of the recording.
func (l *Levels) Add(samples []float32) {
	eachBlock(&l.part, samples, func(b []float64) { l.power = append(l.power, meanSquare(b)) })
}

// eachBlock collects samples into blocks of one second and gives each full
// one to f. A last part second is left out.
func eachBlock(part *[]float64, samples []float32, f func([]float64)) {
	for _, v := range samples {
		*part = append(*part, float64(v))
		if len(*part) == noiseBlock {
			f(*part)
			*part = (*part)[:0]
		}
	}
}

func meanSquare(b []float64) float64 {
	var sum float64
	for _, v := range b {
		sum += v * v
	}
	return sum / float64(len(b))
}

// Noise is the second pass: the spectrum of the quietest seconds.
type Noise struct {
	// Seconds is how many whole seconds the recording has, Silent how many of
	// them are gaps (left out), Quiet how many were taken as quiet.
	Seconds, Silent, Quiet int
	// QuietDB, MedianDB and LoudDB are levels in dBFS (mean square) of the
	// loudest quiet second, the median second and the loudest second.
	QuietDB, MedianDB, LoudDB float64

	cut     float64
	spectra [][]float32 // one per quiet second: power per bin
	part    []float64
}

// Noise starts the second pass, which must see the same samples again.
func (l *Levels) Noise() *Noise {
	n := &Noise{Seconds: len(l.power)}
	var heard []float64
	for _, p := range l.power {
		if p > noiseSilent {
			heard = append(heard, p)
		}
	}
	n.Silent = n.Seconds - len(heard)
	if len(heard) == 0 {
		return n
	}
	slices.Sort(heard)
	take := max(int(float64(len(heard))*quietShare), 1)
	n.cut = heard[take-1]
	n.QuietDB, n.MedianDB, n.LoudDB = decibels(n.cut), decibels(heard[len(heard)/2]), decibels(heard[len(heard)-1])
	return n
}

// Add takes the next samples of the recording.
func (n *Noise) Add(samples []float32) {
	eachBlock(&n.part, samples, func(b []float64) {
		if p := meanSquare(b); p > noiseSilent && p <= n.cut {
			n.spectra = append(n.spectra, spectrum(b))
			n.Quiet++
		}
	})
}

// spectrum is the one-sided power spectrum of a block: Hann windows of
// noiseFFT samples, half over half, averaged, scaled so that the bins add up
// to the mean square.
func spectrum(b []float64) []float32 {
	hann := make([]float64, noiseFFT)
	var weight float64
	for i := range hann {
		hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/noiseFFT)
		weight += hann[i] * hann[i]
	}
	sum := make([]float64, noiseFFT/2+1)
	x := make([]complex128, noiseFFT)
	count := 0
	for at := 0; at+noiseFFT <= len(b); at += noiseFFT / 2 {
		for i := range x {
			x[i] = complex(b[at+i]*hann[i], 0)
		}
		fft(x)
		for k := range sum {
			p := real(x[k])*real(x[k]) + imag(x[k])*imag(x[k])
			if k > 0 && k < noiseFFT/2 {
				p *= 2
			}
			sum[k] += p
		}
		count++
	}
	out := make([]float32, len(sum))
	for k := range sum {
		out[k] = float32(sum[k] / (float64(count) * weight * noiseFFT))
	}
	return out
}

// fft is an in-place radix-2 transform; len(x) must be a power of two.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j |= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		step := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for at := 0; at < n; at += size {
			w := complex(1, 0)
			for k := range size / 2 {
				a, b := x[at+k], x[at+k+size/2]*w
				x[at+k], x[at+k+size/2] = a+b, a-b
				w *= step
			}
		}
	}
}

func decibels(power float64) float64 { return 10 * math.Log10(max(power, 1e-20)) }

// mean is the average spectrum of the quiet seconds.
func (n *Noise) mean() []float64 {
	out := make([]float64, noiseFFT/2+1)
	for _, s := range n.spectra {
		for k, v := range s {
			out[k] += float64(v) / float64(len(n.spectra))
		}
	}
	return out
}

// Band is the noise power in one third-octave band.
type Band struct {
	Low, Centre, High float64 // Hz
	DB                float64 // dBFS
}

// Bands is the average quiet spectrum in third-octave bands from 20 Hz to
// 16 kHz, after one band for all below.
func (n *Noise) Bands() []Band {
	if len(n.spectra) == 0 {
		return nil
	}
	mean := n.mean()
	sum := func(low, high float64) float64 {
		var p float64
		for k, v := range mean {
			if f := float64(k) * noiseBin; f >= low && f < high {
				p += v
			}
		}
		return p
	}
	first := 1000 * math.Pow(2, -17.0/3) // the band around 20 Hz
	edge := math.Pow(2, 1.0/6)
	out := []Band{{Low: 0, Centre: first / edge / 2, High: first / edge, DB: decibels(sum(0, first/edge))}}
	for i := -17; i <= 12; i++ {
		c := 1000 * math.Pow(2, float64(i)/3)
		low, high := c/edge, c*edge
		if i == 12 {
			high = SampleRate/2 + 1
		}
		out = append(out, Band{Low: low, Centre: c, High: min(high, SampleRate/2), DB: decibels(sum(low, high))})
	}
	return out
}

// Tone is a standing peak of the quiet spectrum.
type Tone struct {
	Hz float64
	// DB is the peak's power (its bin and the two beside it) and Above how far
	// its bin stands over the median around it.
	DB, Above float64
	// Share is the share of the quiet seconds in which it stands that far.
	Share float64
}

// Tones is the strongest standing tones, most prominent first, at most count.
func (n *Noise) Tones(count int) []Tone {
	if len(n.spectra) == 0 {
		return nil
	}
	mean := n.mean()
	var out []Tone
	for k := 3; k < len(mean)-3; k++ {
		if mean[k] < slices.Max(mean[k-3:k+4]) {
			continue
		}
		if t := n.toneAt(mean, k); t.Above >= toneProminence {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b Tone) int { return cmp.Or(cmp.Compare(b.Above, a.Above), cmp.Compare(a.Hz, b.Hz)) })
	return out[:min(count, len(out))]
}

// Harmonic is the tone at the peak nearest hz (within 2 bins), for asking
// after mains hum whether or not it stands out.
func (n *Noise) Harmonic(hz float64) Tone {
	if len(n.spectra) == 0 {
		return Tone{Hz: hz}
	}
	mean := n.mean()
	at := int(math.Round(hz / noiseBin))
	best := at
	for k := max(at-2, 1); k <= min(at+2, len(mean)-2); k++ {
		if mean[k] > mean[best] {
			best = k
		}
	}
	return n.toneAt(mean, best)
}

func (n *Noise) toneAt(mean []float64, k int) Tone {
	span := int(math.Round(toneRange / noiseBin))
	low, high := max(k-span, 0), min(k+span+1, len(mean))
	around := func(s []float64) float64 {
		c := slices.Clone(s[low:high])
		slices.Sort(c)
		return c[len(c)/2]
	}
	t := Tone{Hz: float64(k) * noiseBin, DB: decibels(mean[k-1] + mean[k] + mean[k+1]),
		Above: decibels(mean[k]) - decibels(around(mean))}
	stands := 0
	one := make([]float64, len(mean))
	for _, s := range n.spectra {
		for i := low; i < high; i++ {
			one[i] = float64(s[i])
		}
		if decibels(one[k])-decibels(around(one)) >= toneProminence {
			stands++
		}
	}
	t.Share = float64(stands) / float64(len(n.spectra))
	return t
}
