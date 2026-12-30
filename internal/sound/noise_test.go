package sound

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestTheNoiseOfTheQuietSecondsShowsItsToneAndNotTheLoudOnes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	x := make([]float32, 40*s)
	for i := range x {
		sec := i / s
		tt := float64(i) / s
		switch {
		case sec == 0: // a gap
		case sec <= 8: // quiet: faint noise and a 1000 Hz whine at amplitude 0.01
			x[i] = float32(r.NormFloat64()*0.001 + 0.01*math.Sin(2*math.Pi*1000*tt))
		default: // loud: a 4000 Hz call
			x[i] = float32(0.5 * math.Sin(2*math.Pi*4000*tt))
		}
	}
	var l Levels
	l.Add(x[:100_001])
	l.Add(x[100_001:])
	n := l.Noise()
	n.Add(x)
	if n.Seconds != 40 || n.Silent != 1 || n.Quiet < 3 || n.Quiet > 4 {
		t.Fatalf("%+v", *n)
	}
	tones := n.Tones(3)
	if len(tones) == 0 || math.Abs(tones[0].Hz-1000) > 2 || tones[0].Share != 1 {
		t.Fatalf("%+v", tones)
	}
	// A sine of amplitude a has a mean square of a*a/2: -43 dBFS here.
	if math.Abs(tones[0].DB+43) > 1 {
		t.Errorf("the tone is at %.1f dBFS", tones[0].DB)
	}
	for _, b := range n.Bands() {
		if b.Low < 4000 && b.High > 4000 && b.DB > -40 {
			t.Errorf("the loud call is in the noise: %+v", b)
		}
	}
	if h := n.Harmonic(1000); h.Above < 20 {
		t.Errorf("%+v", h)
	}
}
