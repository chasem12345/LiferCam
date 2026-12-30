package soundclip

// The picture of a sound (a spectrogram): time from left to right, 0 to 8 kHz
// from bottom to top, the louder the lighter. Nothing is drawn on it but the
// sound.

import (
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"math/cmplx"
	"slices"
)

const (
	// Width and Height are the picture's size in pixels.
	Width, Height = 640, 160
	// topHz is the frequency at the picture's top edge.
	topHz = 8000
	// fftSize is 16 ms of sound, short enough for a trill to show as strokes
	// and fine enough (62.5 Hz) to tell two notes apart.
	fftSize = 512
	fftStep = fftSize / 4
)

// fft replaces x, whose length is a power of two, with its Fourier transform.
func fft(x []complex128) {
	n := len(x)
	// Put the samples in bit-reversed order.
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
		step := cmplx.Rect(1, -2*math.Pi/float64(size))
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for i := start; i < start+size/2; i++ {
				a, b := x[i], w*x[i+size/2]
				x[i], x[i+size/2] = a+b, a-b
				w *= step
			}
		}
	}
}

// levels is the loudness in dB of each pixel, row 0 at the top.
func levels(pcm []int16) []float64 {
	var window [fftSize]float64
	for i := range window {
		window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/fftSize)
	}
	out := make([]float64, Width*Height)
	buf := make([]complex128, fftSize)
	var power [fftSize/2 + 1]float64
	for x := range Width {
		from, to := x*len(pcm)/Width, (x+1)*len(pcm)/Width
		clear(power[:])
		// Every stretch that starts in this column, the loudest kept, so that a
		// short note is not lost in a long clip.
		for at := from; at == from || at < to; at += fftStep {
			start := at - fftSize/2 // centred on its moment
			for i := range buf {
				var v float64
				if j := start + i; j >= 0 && j < len(pcm) {
					v = float64(pcm[j]) / 32768
				}
				buf[i] = complex(v*window[i], 0)
			}
			fft(buf)
			for k := range power {
				power[k] = max(power[k], real(buf[k])*real(buf[k])+imag(buf[k])*imag(buf[k]))
			}
		}
		for y := range Height {
			hz := (float64(Height-1-y) + 0.5) * topHz / Height
			bin := hz * fftSize / Rate
			k := int(bin)
			f := bin - float64(k)
			p := power[k]*(1-f) + power[k+1]*f
			out[y*Width+x] = 10 * math.Log10(p+1e-12)
		}
	}
	return out
}

// The colours from silence to the loudest, each step lighter than the one
// before, so that the picture also reads without colour. It is dark at the
// bottom end, and so sits on a light page as it does on a dark one.
var stops = []color.RGBA{
	{13, 16, 24, 255},
	{40, 30, 84, 255},
	{112, 36, 110, 255},
	{188, 58, 82, 255},
	{238, 118, 40, 255},
	{250, 190, 60, 255},
	{252, 253, 200, 255},
}

func palette() color.Palette {
	p := make(color.Palette, 256)
	for i := range p {
		f := float64(i) / 255 * float64(len(stops)-1)
		k := min(int(f), len(stops)-2)
		f -= float64(k)
		a, b := stops[k], stops[k+1]
		mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-f) + float64(b)*f)) }
		p[i] = color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255}
	}
	return p
}

// Picture draws samples (32 kHz mono). The scale is each clip's own: the usual
// level of the clip, its noise, is dark, and its loudest sounds are light.
func Picture(pcm []int16) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, Width, Height), palette())
	if len(pcm) == 0 {
		return img
	}
	db := levels(pcm)
	sorted := slices.Clone(db)
	slices.Sort(sorted)
	floor := sorted[len(sorted)*60/100]
	// At least 30 dB from dark to light, so that noise alone stays dim.
	top := max(sorted[len(sorted)*998/1000], floor+30)
	for i, v := range db {
		img.Pix[i] = uint8(max(0, min(255, (v-floor)/(top-floor)*255)))
	}
	return img
}

// WritePicture writes Picture as a PNG.
func WritePicture(w io.Writer, pcm []int16) error {
	return png.Encode(w, Picture(pcm))
}
