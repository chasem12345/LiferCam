package sound

import (
	"context"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

func TestTheSecondModelsWindowsAreThreeSecondsEveryOneAndAHalf(t *testing.T) {
	for _, c := range []struct {
		name   string
		length int
		want   []int
	}{
		{"2 s is one padded window", 2 * s, []int{0}},
		{"exactly 3 s", 3 * s, []int{0}},
		{"6 s", 6 * s, []int{0, 3 * s / 2, 3 * s}},
		{"1 s left over: no tail", 4 * s, []int{0}},
		{"more than 1 s left over", 41 * s / 10, []int{0, 41*s/10 - 3*s}},
	} {
		if got := V3Shape.Starts(c.length); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		// The Windower gives the same windows from sound that comes in pieces.
		w := V3Shape.windower()
		var got []int
		emit := func(start int, window []float32) error {
			if len(window) != V3Shape.Window {
				t.Fatalf("%s: a window of %d", c.name, len(window))
			}
			got = append(got, start)
			return nil
		}
		for left := c.length; left > 0; left -= 7001 {
			w.Add(make([]float32, min(left, 7001)), emit) //nolint:errcheck // emit gives none
		}
		w.Tail(emit) //nolint:errcheck // emit gives none
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: the Windower gave %v, want %v", c.name, got, c.want)
		}
	}
}

// shortFake scores like a model with 3 s windows whose outputs are
// probabilities.
type shortFake struct {
	labels *LabelMap
	out    []float32
	t      *testing.T
}

func (f shortFake) Shape() Shape { return V3Shape }

func (f shortFake) Window(_ context.Context, x []float32) ([]Score, error) {
	if len(x) != V3Shape.Window {
		f.t.Fatalf("a window of %d samples", len(x))
	}
	return probabilities(f.labels, f.out)
}

func TestAListenerCutsWindowsAsItsScorerAsks(t *testing.T) {
	f := shortFake{labels: five(t), out: []float32{0.7, 0.2, 0, 0.99, 0.6}, t: t}
	var from []time.Duration
	l := NewListener(f, ListenOptions{OnWindow: func(w WindowResult) { from = append(from, w.From) }})
	if _, err := l.Feed(context.Background(), tone(6*s), time.Time{}); err != nil {
		t.Fatal(err)
	}
	runs, err := l.Finish(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(from, []time.Duration{0, ms(1500), ms(3000)}) {
		t.Fatalf("windows at %v", from)
	}
	// Two labels are sp-a: the best counts, as it is. The unmapped 0.99 is nothing.
	if len(runs) != 1 || runs[0].ID != "sp-a" || runs[0].To != 6*time.Second || math.Abs(runs[0].P-0.7) > 1e-6 {
		t.Fatalf("%+v", runs)
	}
}

func TestOutputsThatAreNotProbabilitiesAreRefused(t *testing.T) {
	m := five(t)
	for _, bad := range []float32{-0.1, 1.1, 7, float32(math.NaN())} {
		if _, err := probabilities(m, []float32{0, bad, 0, 0, 0}); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if _, err := probabilities(m, []float32{0, 1}); err == nil {
		t.Error("too few outputs were accepted")
	}
}

// aPlace is what birdid.Place answers: one bird of the state (rare this
// month), one never recorded in it.
type aPlace struct{}

func (aPlace) Recorded(id string) (bool, bool) { return id != "never", true }
func (aPlace) Listed(string) (bool, bool)      { return true, true }
func (aPlace) MonthShare(string) (float64, bool) {
	return RareShare / 9, true
}

func TestThePlaceRulesApplyToAnyModelsScores(t *testing.T) {
	if HeardHere(aPlace{}, "never") || !HeardHere(aPlace{}, "sp-a") {
		t.Error("HeardHere")
	}
	if got := HeardFloor(aPlace{}, "sp-a"); math.Abs(got-0.9) > 1e-9 {
		t.Errorf("floor %v", got)
	}
}

// The real second model, when LIFERCAM_SOUND_V3 names its folder.
func TestRealV3Model(t *testing.T) {
	dir := os.Getenv("LIFERCAM_SOUND_V3")
	if dir == "" {
		t.Skip("LIFERCAM_SOUND_V3 is not set")
	}
	if _, err := os.Stat(dir + "/" + V3File); err != nil {
		t.Skip("the model file is not there")
	}
	m, err := LoadV3(dir, Options{Threads: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if !slices.Equal(m.net.Inputs, []string{"input"}) || !slices.Equal(m.net.Outputs, []string{"predictions", "embeddings"}) {
		t.Fatalf("names %v %v", m.net.Inputs, m.net.Outputs)
	}
	if m.Labels.Labels() != 11725 {
		t.Fatalf("%d labels", m.Labels.Labels())
	}
	// Silence must give numbers (version 3.0.1 says it does), and no bird.
	for name, x := range map[string][]float32{"silence": make([]float32, V3Shape.Window), "short silence": make([]float32, s), "tone": tone(V3Shape.Window)} {
		before := slices.Clone(x)
		a, err := m.Window(context.Background(), x)
		if err != nil {
			t.Fatal(name, err)
		}
		b, err := m.Window(context.Background(), x)
		if err != nil {
			t.Fatal(name, err)
		}
		if !slices.Equal(x, before) || !slices.Equal(a, b) || len(a) != m.Labels.Species() {
			t.Fatalf("%s: the window changed, or the scores did", name)
		}
		top := Top(a, 3)
		t.Logf("%s, top: %v", name, top)
		if name != "tone" && top[0].P >= DefaultFloor {
			t.Errorf("%s is heard as %s at %.3f", name, top[0].ID, top[0].P)
		}
	}
}
