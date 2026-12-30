package sound

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

const s = SampleRate

// LiferList's window cases, with the same numbers.
func TestWindowStartsFollowLiferListsRules(t *testing.T) {
	if Window != 160_000 || Hop != 80_000 {
		t.Fatalf("window %d, hop %d", Window, Hop)
	}
	for _, c := range []struct {
		name   string
		length int
		want   []int
	}{
		{"empty", 0, []int{0}},
		{"3 s is one padded window", 3 * s, []int{0}},
		{"exactly 5 s", 5 * s, []int{0}},
		{"6.5 s: a tail from the end", 13 * s / 2, []int{0, 13*s/2 - Window}},
		{"exactly 1 s left over: no tail", 6 * s, []int{0}},
		{"one sample more: a tail", 6*s + 1, []int{0, 6*s + 1 - Window}},
		{"5.9 s", 59 * s / 10, []int{0}},
		{"7.5 s", 15 * s / 2, []int{0, Hop}},
		{"12.5 s", 25 * s / 2, []int{0, Hop, 2 * Hop, 3 * Hop}},
		{"15 s is 5 windows", 15 * s, []int{0, Hop, 2 * Hop, 3 * Hop, 4 * Hop}},
		{"13.7 s", 137 * s / 10, []int{0, Hop, 2 * Hop, 3 * Hop, 137*s/10 - Window}},
	} {
		if got := WindowStarts(c.length); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	long := WindowStarts(600 * s)
	if len(long) != 239 || long[238] != 595*s {
		t.Errorf("600 s: %d windows, last at %d", len(long), long[len(long)-1])
	}
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-6 }

func TestNormaliseBringsEachWindowsPeakToAQuarter(t *testing.T) {
	w := make([]float32, Window)
	for i := range w {
		w[i] = 0.5
	}
	w[10] = -0.5
	if p := Normalise(w); p != 0.5 || !near(w[0], 0.25) || !near(w[10], -0.25) {
		t.Fatalf("peak %v, w[0] %v, w[10] %v", p, w[0], w[10])
	}
	// The scale is a float32, as numpy's is.
	y := []float32{0.0001, 0.123456}
	scale := float32(0.25 / float64(y[1]))
	want := float32(0.0001) * scale
	if Normalise(y); y[0] != want {
		t.Fatalf("%v, want %v", y[0], want)
	}
	zero := make([]float32, 100)
	if p := Normalise(zero); p != 0 || zero[0] != 0 || zero[99] != 0 {
		t.Fatal("a silent window was changed")
	}
}

// ramp's values say where they came from.
func ramp(n int) []float32 {
	x := make([]float32, n)
	for i := range x {
		x[i] = float32(i+1) / 1e6
	}
	return x
}

type cut struct {
	start int
	data  []float32
}

// windows feeds x in pieces of the sizes next gives and collects what comes
// out, with the file's tail when file is set.
func windows(t *testing.T, x []float32, file bool, next func() int) []cut {
	t.Helper()
	w := NewWindower()
	var out []cut
	emit := func(start int, data []float32) error {
		out = append(out, cut{start, slices.Clone(data)})
		return nil
	}
	for len(x) > 0 {
		n := min(next(), len(x))
		if err := w.Add(x[:n], emit); err != nil {
			t.Fatal(err)
		}
		x = x[n:]
	}
	if file {
		if err := w.Tail(emit); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// wantCuts is the file cut the plain way, from the whole of it in memory.
func wantCuts(x []float32) []cut {
	var out []cut
	for _, start := range WindowStarts(len(x)) {
		w := make([]float32, Window)
		copy(w, x[start:])
		out = append(out, cut{start, w})
	}
	return out
}

func sameCuts(t *testing.T, what string, got, want []cut) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d windows, want %d", what, len(got), len(want))
	}
	for i := range got {
		if got[i].start != want[i].start || !slices.Equal(got[i].data, want[i].data) {
			t.Fatalf("%s: window %d starts at %d, want %d, or its samples differ", what, i, got[i].start, want[i].start)
		}
	}
}

func TestSoundFedInOddPiecesGivesTheSameWindows(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{1, 3 * s, 5 * s, 6 * s, 6*s + 1, 13 * s / 2, 15 * s, 31*s + 7} {
		x := ramp(n)
		whole := windows(t, x, true, func() int { return n })
		sameCuts(t, "whole", whole, wantCuts(x))
		sameCuts(t, "4096 at a time", windows(t, x, true, func() int { return 4096 }), whole)
		sameCuts(t, "odd pieces", windows(t, x, true, func() int { return 1 + r.IntN(200_003) }), whole)
	}
}

func TestAStreamHasNoTailAndYieldsTheNewestFiveSecondsEveryHop(t *testing.T) {
	x := ramp(13 * s) // 13 s: full windows at 0, 2.5, 5 and 7.5 s
	got := windows(t, x, false, func() int { return 999 })
	if len(got) != 4 {
		t.Fatalf("%d windows", len(got))
	}
	for i, c := range got {
		if c.start != i*Hop || c.data[0] != x[i*Hop] || c.data[Window-1] != x[i*Hop+Window-1] {
			t.Fatalf("window %d starts at %d", i, c.start)
		}
	}
	if len(windows(t, ramp(3*s), false, func() int { return 999 })) != 0 {
		t.Fatal("a stream gave a window before 5 s")
	}
}

func TestPCM16BecomesSamplesOverAFullScaleOf32768(t *testing.T) {
	got := FromPCM16(nil, []byte{0, 0, 0xff, 0x7f, 0, 0x80, 0, 0x40, 9})
	want := []float32{0, 32767.0 / 32768, -1, 0.5}
	if !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}
