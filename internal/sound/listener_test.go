package sound

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
)

// logitFor inverts Calibrate, so a test can ask for a probability.
func logitFor(p float64) float32 { return float32((math.Log(p/(1-p)) - Intercept) / Slope) }

const low = -20 // p about 0

// mapOf builds a label map through the real parser, so the tests also use its
// checks. "" is an unmapped label.
func mapOf(t *testing.T, ids []string, also map[int][]string) *LabelMap {
	t.Helper()
	labels := "["
	for j, id := range ids {
		if j > 0 {
			labels += ","
		}
		switch {
		case id == "":
			labels += `{"id":null}`
		case also[j] != nil:
			labels += fmt.Sprintf(`{"id":%q,"also":[%q]}`, id, also[j][0])
		default:
			labels += fmt.Sprintf(`{"id":%q}`, id)
		}
	}
	labels += "]"
	m, err := ParseLabelMap(mapFile(labels))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// fake gives window n (in the order asked) the logits script names; the rest
// are low.
type fake struct {
	labels *LabelMap
	script func(n int) map[int]float32
	seen   int
}

func (f *fake) Window(_ context.Context, _ []float32) ([]Score, error) {
	l := make([]float32, f.labels.Labels())
	for j := range l {
		l[j] = low
	}
	if f.script != nil {
		for j, v := range f.script(f.seen) {
			l[j] = v
		}
	}
	f.seen++
	return f.labels.Scores(l)
}

// five is LiferList's test map: labels 0 and 4 are one species, 3 is unmapped.
func five(t *testing.T) *LabelMap { return mapOf(t, []string{"sp-a", "sp-b", "sp-c", "", "sp-a"}, nil) }

func tone(samples int) []float32 {
	x := make([]float32, samples)
	for i := range x {
		x[i] = float32(0.3 * math.Sin(float64(i)/7))
	}
	return x
}

// file runs a whole file through a Listener, in pieces.
func file(t *testing.T, sc Scorer, o ListenOptions, samples int) ([]Run, int) {
	t.Helper()
	windows := 0
	o.OnWindow = func(WindowResult) { windows++ }
	l := NewListener(sc, o)
	var runs []Run
	x := tone(samples)
	for len(x) > 0 {
		n := min(12_345, len(x))
		c, err := l.Feed(context.Background(), x[:n], time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		runs, x = append(runs, c...), x[n:]
	}
	c, err := l.Finish(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	runs = append(runs, c...)
	SortRuns(runs)
	return runs, windows
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

type want struct {
	id       string
	from, to int // ms
	p        float64
}

func check(t *testing.T, runs []Run, wants ...want) {
	t.Helper()
	if len(runs) != len(wants) {
		t.Fatalf("%d runs %+v, want %d", len(runs), runs, len(wants))
	}
	for i, w := range wants {
		r := runs[i]
		if r.ID != w.id || r.From != ms(w.from) || r.To != ms(w.to) || math.Abs(r.P-w.p) > 1e-5 {
			t.Errorf("run %d: %s %v-%v %.6f, want %s %v-%v %v", i, r.ID, r.From, r.To, r.P, w.id, ms(w.from), ms(w.to), w.p)
		}
	}
}

func TestCalibrationIsLiferLists(t *testing.T) {
	for _, c := range []struct{ logit, p float64 }{
		{10 / 0.97, 0.5}, {12.474, 0.8909}, {12.261, 0.8692}, {0, 1 / (1 + math.Exp(10))},
	} {
		if got := Calibrate(float32(c.logit)); math.Abs(got-c.p) > 1e-4 {
			t.Errorf("Calibrate(%v) = %v, want %v", c.logit, got, c.p)
		}
	}
	if Calibrate(-100) <= 0 || Calibrate(100) > 1 {
		t.Error("out of range")
	}
}

func TestOnlySpeciesAtOrAboveTheFloorAreHeard(t *testing.T) {
	script := func(n int) map[int]float32 { return map[int]float32{0: logitFor(0.8), 1: logitFor(0.45)} }
	runs, _ := file(t, &fake{labels: five(t), script: script}, ListenOptions{}, 5*s)
	check(t, runs, want{"sp-a", 0, 5000, 0.8})
	runs, _ = file(t, &fake{labels: five(t), script: script}, ListenOptions{Floor: 0.4}, 5*s)
	check(t, runs, want{"sp-a", 0, 5000, 0.8}, want{"sp-b", 0, 5000, 0.45})
	// Exactly the floor counts; a hair above the p does not.
	floor := Calibrate(logitFor(0.7))
	seven := func(int) map[int]float32 { return map[int]float32{0: logitFor(0.7)} }
	runs, _ = file(t, &fake{labels: five(t), script: seven}, ListenOptions{Floor: floor}, 5*s)
	check(t, runs, want{"sp-a", 0, 5000, 0.7})
	runs, _ = file(t, &fake{labels: five(t), script: seven}, ListenOptions{Floor: floor + 1e-9}, 5*s)
	check(t, runs)
}

func TestTwoLabelsOfOneSpeciesFoldToTheBestAndUnmappedIsIgnored(t *testing.T) {
	f := &fake{labels: five(t), script: func(int) map[int]float32 {
		return map[int]float32{0: logitFor(0.6), 4: logitFor(0.9), 3: logitFor(0.99)}
	}}
	runs, _ := file(t, f, ListenOptions{}, 5*s)
	check(t, runs, want{"sp-a", 0, 5000, 0.9})
}

func TestConsecutiveWindowsMergeIntoOneRunAtItsBest(t *testing.T) {
	f := &fake{labels: five(t), script: func(n int) map[int]float32 {
		if n >= 1 && n <= 3 {
			return map[int]float32{1: logitFor([]float64{0, 0.6, 0.9, 0.7}[n])}
		}
		return nil
	}}
	runs, n := file(t, f, ListenOptions{}, 15*s)
	if n != 5 {
		t.Fatalf("%d windows", n)
	}
	check(t, runs, want{"sp-b", 2500, 12_500, 0.9})
}

func TestOneMissedWindowEndsARun(t *testing.T) {
	f := &fake{labels: five(t), script: func(n int) map[int]float32 {
		if n == 2 {
			return nil
		}
		return map[int]float32{0: logitFor([]float64{0.6, 0.7, 0, 0.95, 0.8}[n])}
	}}
	runs, _ := file(t, f, ListenOptions{}, 15*s)
	check(t, runs, want{"sp-a", 0, 7500, 0.7}, want{"sp-a", 7500, 15_000, 0.95})
}

func TestTheTailWindowJoinsTheRunAndAShortFilesRunEndsWithTheFile(t *testing.T) {
	always := func(int) map[int]float32 { return map[int]float32{0: logitFor(0.7)} }
	runs, n := file(t, &fake{labels: five(t), script: always}, ListenOptions{}, 13*s/2)
	if n != 2 {
		t.Fatalf("%d windows", n)
	}
	check(t, runs, want{"sp-a", 0, 6500, 0.7})
	runs, n = file(t, &fake{labels: five(t), script: always}, ListenOptions{}, 3*s)
	if n != 1 {
		t.Fatalf("%d windows", n)
	}
	check(t, runs, want{"sp-a", 0, 3000, 0.7})
	runs, n = file(t, &fake{labels: five(t), script: always}, ListenOptions{}, 600*s)
	if n != 239 {
		t.Fatalf("%d windows", n)
	}
	check(t, runs, want{"sp-a", 0, 600_000, 0.7})
	if _, n = file(t, &fake{labels: five(t), script: always}, ListenOptions{}, 0); n != 0 {
		t.Fatalf("an empty file gave %d windows", n)
	}
}

func TestALabelWithAlsoFeedsBothSpeciesAndTheBestLabelWins(t *testing.T) {
	// sp-h is label 0's also and label 3's own species.
	labels := mapOf(t, []string{"sp-a", "sp-b", "", "sp-h"}, map[int][]string{0: {"sp-h"}})
	f := &fake{labels: labels, script: func(n int) map[int]float32 {
		if n == 0 {
			return map[int]float32{0: logitFor(0.9), 3: logitFor(0.6)}
		}
		return map[int]float32{0: logitFor(0.2), 3: logitFor(0.7)}
	}}
	runs, _ := file(t, f, ListenOptions{}, 15*s/2)
	check(t, runs, want{"sp-a", 0, 5000, 0.9}, want{"sp-h", 0, 7500, 0.9})
}

func TestCapKeepsTheHighestAndGivesThemByStart(t *testing.T) {
	var runs []Run
	for i := range 70 {
		runs = append(runs, Run{ID: fmt.Sprintf("s%02d", i), From: ms(i * 100), To: ms(i*100 + 5000), P: 0.5})
	}
	if got := Cap(runs, MaxRuns); len(got) != 60 || !slices.Equal(got, runs[:60]) {
		t.Fatalf("equal p: %d runs, the first by start should stay", len(got))
	}
	late := slices.Clone(runs)
	for i := 65; i < 70; i++ {
		late[i].P = 0.99
	}
	got := Cap(late, MaxRuns)
	if len(got) != 60 || !slices.Equal(got[55:], late[65:]) || got[54].ID != "s54" {
		t.Fatalf("the five best are not kept in order: %v", got[50:])
	}
	if len(Cap(runs[:5], MaxRuns)) != 5 {
		t.Fatal("a short list was cut")
	}
}

func TestTheSpeciesFilterDropsBeforeTheFloor(t *testing.T) {
	f := &fake{labels: five(t), script: func(int) map[int]float32 {
		return map[int]float32{0: logitFor(0.9), 1: logitFor(0.8)}
	}}
	var scores []Score
	l := NewListener(f, ListenOptions{
		Allow:    func(id string) bool { return id != "sp-a" },
		OnWindow: func(w WindowResult) { scores = w.Scores },
	})
	if _, err := l.Feed(context.Background(), tone(5*s), time.Time{}); err != nil {
		t.Fatal(err)
	}
	runs, err := l.Finish(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	check(t, runs, want{"sp-b", 0, 5000, 0.8})
	if len(scores) != 2 || Top(scores, 1)[0].ID != "sp-b" {
		t.Fatalf("scores %v", scores)
	}
}

func TestTheQuietGateIsOffUnlessAskedForAndASkippedWindowEndsARun(t *testing.T) {
	always := func(int) map[int]float32 { return map[int]float32{0: logitFor(0.7)} }
	x := make([]float32, 20*s) // loud, then silent from 5 s to 15 s, then loud
	for i := range x {
		if i < 5*s || i >= 15*s {
			x[i] = 0.2
		}
	}
	for _, gate := range []float64{0, 0.01} {
		f := &fake{labels: five(t), script: always}
		skipped := 0
		l := NewListener(f, ListenOptions{QuietPeak: gate, OnWindow: func(w WindowResult) {
			if w.Skipped {
				skipped++
			}
		}})
		runs, err := l.Feed(context.Background(), x, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		more, err := l.Finish(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, more...)
		if gate == 0 {
			if skipped != 0 || f.seen != 7 {
				t.Fatalf("no gate: %d skipped, %d scored", skipped, f.seen)
			}
			check(t, runs, want{"sp-a", 0, 20_000, 0.7})
		} else {
			// The windows at 5, 7.5 and 10 s are wholly silent.
			if skipped != 3 || f.seen != 4 {
				t.Fatalf("gate: %d skipped, %d scored", skipped, f.seen)
			}
			check(t, runs, want{"sp-a", 0, 7500, 0.7}, want{"sp-a", 12_500, 20_000, 0.7})
		}
	}
}

func TestAStreamReportsARunWhenItClosesWithClockTimes(t *testing.T) {
	f := &fake{labels: five(t), script: func(n int) map[int]float32 {
		if n == 1 || n == 2 || n >= 5 {
			return map[int]float32{0: logitFor(0.7)}
		}
		return nil
	}}
	l := NewListener(f, ListenOptions{})
	begin := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	var runs []Run
	closedAt := -1
	// One second at a time, each piece stamped with the time of its end.
	for sec := 1; sec <= 20; sec++ {
		c, err := l.Feed(context.Background(), tone(s), begin.Add(time.Duration(sec)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if len(c) > 0 && closedAt < 0 {
			closedAt = sec
		}
		runs = append(runs, c...)
	}
	// Window 3 (7.5 to 12.5 s) is the first without it.
	if closedAt != 13 {
		t.Errorf("the run was reported after %d s, want 13", closedAt)
	}
	check(t, runs, want{"sp-a", 2500, 10_000, 0.7})
	if !runs[0].Start.Equal(begin.Add(ms(2500))) || !runs[0].End.Equal(begin.Add(ms(10_000))) {
		t.Errorf("clock times %v to %v", runs[0].Start, runs[0].End)
	}
	// The open run comes out at the break, without a tail window.
	seen := f.seen
	last := l.Break()
	check(t, last, want{"sp-a", 12_500, 20_000, 0.7})
	if f.seen != seen {
		t.Error("Break scored a window")
	}
	if len(l.Break()) != 0 {
		t.Error("a second Break gave runs")
	}
}

type failing struct{}

func (failing) Window(context.Context, []float32) ([]Score, error) { return nil, errors.New("boom") }

func TestAScorersErrorComesOut(t *testing.T) {
	l := NewListener(failing{}, ListenOptions{})
	if _, err := l.Feed(context.Background(), tone(6*s), time.Time{}); err == nil {
		t.Fatal("no error from Feed")
	}
}
