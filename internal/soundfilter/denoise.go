package soundfilter

// Spectral subtraction. The sound is cut into frames of 1024 samples, half
// over half, each under a Hann window (which at half overlap adds up to
// exactly one, so frames left alone give the sound back). The noise in each
// frequency bin is the mean of the quietest fifth of the frames of the last
// ten seconds. Each bin is then turned down by how much of it that noise is,
// taken a little over (over), and never below a share of what it was (floor).

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

const (
	frameLen = 1024
	frameHop = frameLen / 2
	frameBin = frameLen/2 + 1
	// Delay is how many samples late the sound comes out when noise is taken
	// away: 32 ms.
	Delay = frameLen
	// history is ten seconds of frames, and refresh how often the noise is
	// worked out again (a quarter of a second).
	history = 10 * Rate / frameHop
	refresh = 16
	// quietShare is the share of the frames taken as noise alone.
	quietShare = 0.2
	// silent: a frame this weak is a gap in the sound, not its noise.
	silent = 1e-9
)

// levels are over-subtraction and spectral floor for denoise 1, 2 and 3.
var levels = [...]struct{ over, floor float64 }{{1, 0.1}, {1.5, 0.06}, {2, 0.03}}

var (
	hann    [frameLen]float64
	twiddle [frameLen / 2]complex128
)

func init() {
	for i := range hann {
		hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/frameLen)
	}
	for i := range twiddle {
		sin, cos := math.Sincos(-2 * math.Pi * float64(i) / frameLen)
		twiddle[i] = complex(cos, sin)
	}
}

// fft is an in-place radix-2 transform of frameLen points.
func fft(x *[frameLen]complex128) {
	shift := 64 - bits.TrailingZeros(frameLen)
	for i := range x {
		if j := int(bits.Reverse64(uint64(i)) >> shift); j > i {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= frameLen; size <<= 1 {
		stride := frameLen / size
		for at := 0; at < frameLen; at += size {
			for k := range size / 2 {
				a, b := x[at+k], x[at+k+size/2]*twiddle[k*stride]
				x[at+k], x[at+k+size/2] = a+b, a-b
			}
		}
	}
}

type denoiser struct {
	over, floor float64

	in    [frameLen]float64 // the newest samples
	have  int               // new ones since the last frame
	add   [frameLen]float64 // frames laid over one another
	out   []float32         // ready to give
	x     [frameLen]complex128
	first bool // the next frame is half made of nothing

	power      [][frameBin]float32 // of the last frames, circular
	energy     []float64
	at, frames int // where the next goes, and how many were ever kept
	noise      [frameBin]float64
	known      bool
	order      []int
}

func newDenoiser(level int) *denoiser {
	l := levels[min(max(level, 1), len(levels))-1]
	// Delay samples of quiet wait to be given, so that there is always as much
	// to give as was taken.
	return &denoiser{over: l.over, floor: l.floor, first: true, out: make([]float32, frameHop, 4*frameLen)}
}

func (d *denoiser) run(x []float32) {
	for len(x) > 0 {
		n := min(len(x), frameHop-d.have)
		for i := range n {
			d.in[frameHop+d.have+i] = float64(x[i])
		}
		d.have += n
		if d.have == frameHop {
			d.frame()
			d.have = 0
		}
		copy(x[:n], d.out)
		d.out = d.out[:copy(d.out, d.out[n:])]
		x = x[n:]
	}
}

// frame cleans the newest frame and lets the half that is now whole go.
func (d *denoiser) frame() {
	for i := range d.x {
		d.x[i] = complex(d.in[i]*hann[i], 0)
	}
	fft(&d.x)
	var power [frameBin]float32
	var energy float64
	for k := range power {
		p := real(d.x[k])*real(d.x[k]) + imag(d.x[k])*imag(d.x[k])
		power[k] = float32(p)
		energy += p
	}
	if !d.first && energy > silent {
		d.keep(power, energy)
	}
	d.first = false
	if d.known {
		for k := range power {
			gain := d.floor
			if p := float64(power[k]); p > 0 {
				gain = max(1-d.over*math.Sqrt(d.noise[k]/p), d.floor)
			}
			d.x[k] *= complex(gain, 0)
			if k > 0 && k < frameLen/2 {
				d.x[frameLen-k] *= complex(gain, 0)
			}
		}
	}
	// The way back is the way there with both sides conjugated.
	for i := range d.x {
		d.x[i] = complex(real(d.x[i]), -imag(d.x[i]))
	}
	fft(&d.x)
	for i := range d.add {
		d.add[i] += real(d.x[i]) / frameLen
	}
	for _, v := range d.add[:frameHop] {
		d.out = append(d.out, float32(v))
	}
	copy(d.add[:], d.add[frameHop:])
	clear(d.add[frameHop:])
	copy(d.in[:], d.in[frameHop:])
}

// keep adds a frame to the last ten seconds and now and then works the noise
// out from them.
func (d *denoiser) keep(power [frameBin]float32, energy float64) {
	if len(d.power) < history {
		d.power, d.energy = append(d.power, power), append(d.energy, energy)
	} else {
		d.power[d.at], d.energy[d.at] = power, energy
	}
	d.at = (d.at + 1) % history
	d.frames++
	if d.frames%refresh != 0 {
		return
	}
	d.order = d.order[:0]
	for i := range d.energy {
		d.order = append(d.order, i)
	}
	slices.SortFunc(d.order, func(a, b int) int { return cmp.Compare(d.energy[a], d.energy[b]) })
	take := max(int(float64(len(d.order))*quietShare), 1)
	var sum [frameBin]float64
	for _, i := range d.order[:take] {
		for k, v := range d.power[i] {
			sum[k] += float64(v)
		}
	}
	for k := range sum {
		d.noise[k] = sum[k] / float64(take)
	}
	d.known = true
}
