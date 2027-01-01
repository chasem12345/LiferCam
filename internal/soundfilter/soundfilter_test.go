package soundfilter

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"lifercam/internal/config"
)

func tone(n int, hz, amp float64) []float32 {
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(amp * math.Sin(2*math.Pi*hz*float64(i)/Rate))
	}
	return x
}

func noise(n int, amp float64) []float32 {
	r := rand.New(rand.NewPCG(1, 2))
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(amp * r.NormFloat64())
	}
	return x
}

// strength is how much of the tone at hz is in x, as an amplitude.
func strength(x []float32, hz float64) float64 {
	var re, im float64
	for i, v := range x {
		sin, cos := math.Sincos(2 * math.Pi * hz * float64(i) / Rate)
		re, im = re+float64(v)*cos, im+float64(v)*sin
	}
	return 2 * math.Hypot(re, im) / float64(len(x))
}

func db(a, b float64) float64 { return 20 * math.Log10(a/b) }

func rms(x []float32) float64 {
	var sum float64
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(x)))
}

func TestHighAndLowPassTakeAwayTheirSideOnly(t *testing.T) {
	for _, c := range []struct {
		name       string
		f          config.SoundFilter
		gone, kept float64
	}{
		{"high-pass 300", config.SoundFilter{HighpassHz: 300}, 50, 3000},
		{"low-pass 8000", config.SoundFilter{LowpassHz: 8000}, 15000, 3000},
	} {
		x := tone(2*Rate, c.gone, 0.3)
		for i, v := range tone(2*Rate, c.kept, 0.3) {
			x[i] += v
		}
		New(c.f).Apply(x)
		x = x[Rate:] // past the start
		gone, kept := db(strength(x, c.gone), 0.3), db(strength(x, c.kept), 0.3)
		if gone > -30 || math.Abs(kept) >= 1 {
			t.Errorf("%s: %.0f Hz %+.1f dB, %.0f Hz %+.1f dB", c.name, c.gone, gone, c.kept, kept)
		}
	}
}

func TestAllOffChangesNothing(t *testing.T) {
	c := New(config.SoundFilter{})
	if c != nil {
		t.Fatal("a filter was made for nothing")
	}
	x := noise(5000, 0.2)
	want := slices.Clone(x)
	c.Apply(x)
	c.Reset()
	if !slices.Equal(x, want) {
		t.Fatal("the sound changed")
	}
}

func TestDenoiseAtNoLevelGivesTheSoundBackLate(t *testing.T) {
	// Before the noise is known (a quarter of a second) nothing is turned down:
	// the frames laid over one another are the sound, Delay samples late.
	x := noise(4000, 0.2)
	want := slices.Clone(x)
	New(config.SoundFilter{Denoise: 2}).Apply(x)
	for i := Delay; i < len(x); i++ {
		if math.Abs(float64(x[i]-want[i-Delay])) > 1e-5 {
			t.Fatalf("sample %d is %v, the sound's %v", i, x[i], want[i-Delay])
		}
	}
	if Delay*1000/Rate >= 100 {
		t.Fatal("too late")
	}
}

func TestDenoiseLowersSteadyNoiseAndKeepsABurst(t *testing.T) {
	x := noise(8*Rate, 0.02)
	burst := tone(Rate/2, 3000, 0.3)
	at := 6 * Rate
	for i, v := range burst {
		x[at+i] += v
	}
	before := slices.Clone(x)
	New(config.SoundFilter{Denoise: 2}).Apply(x)
	got := db(rms(x[2*Rate:5*Rate]), rms(before[2*Rate:5*Rate]))
	if got > -6 {
		t.Errorf("the noise came down by only %.1f dB", -got)
	}
	from := at + Delay + 512
	kept := db(strength(x[from:from+Rate/4], 3000), 0.3)
	if math.Abs(kept) > 3 {
		t.Errorf("the burst changed by %.1f dB", kept)
	}
	t.Logf("noise %.1f dB, burst %+.2f dB", got, kept)
}

func TestHowTheSoundIsCutDoesNotMatter(t *testing.T) {
	f := config.SoundFilter{HighpassHz: 200, LowpassHz: 10000, Denoise: 3}
	x := noise(2*Rate+123, 0.1)
	in := func(size int) []float32 {
		out := slices.Clone(x)
		c := New(f)
		for at := 0; at < len(out); at += size {
			c.Apply(out[at:min(at+size, len(out))])
		}
		return out
	}
	whole := in(4096)
	for _, size := range []int{1, 511, len(x)} {
		if !slices.Equal(in(size), whole) {
			t.Errorf("pieces of %d give another sound", size)
		}
	}
}
