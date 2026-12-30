package track

import (
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"lifercam/internal/core"
)

var t0 = time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

const dt = 200 * time.Millisecond // 5 frames a second

func at(frame int) time.Time { return t0.Add(time.Duration(frame) * dt) }

// det makes a detection from a centre and a size.
func det(cx, cy, w, h, score float64) core.Detection {
	return core.Detection{Box: core.Box{cx - w/2, cy - h/2, cx + w/2, cy + h/2}, Score: score}
}

// run feeds frames (one slice of detections each) and collects everything.
type result struct {
	updates []Update
	ended   []core.Track
}

func run(tr *Tracker, frames [][]core.Detection) result {
	var r result
	for i, f := range frames {
		u := tr.Update(at(i), f)
		r.updates = append(r.updates, u)
		r.ended = append(r.ended, u.Ended...)
	}
	return r
}

func ids(u Update) []int64 {
	var out []int64
	for _, a := range u.Active {
		out = append(out, a.ID)
	}
	return out
}

func TestSteadyBird(t *testing.T) {
	var frames [][]core.Detection
	for i := 0; i < 30; i++ {
		frames = append(frames, []core.Detection{det(100+6*float64(i), 200, 40, 40, 0.8)})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	for i, u := range r.updates {
		if len(u.Active) != 1 || u.Active[0].ID != 1 || !u.Active[0].Matched || u.Active[0].DetIndex != 0 {
			t.Fatalf("frame %d: active = %+v", i, u.Active)
		}
	}
	end := tr.Flush(at(30))
	if len(end) != 1 {
		t.Fatalf("flush gave %d tracks", len(end))
	}
	got := end[0]
	if got.ID != 1 || got.Camera != "cam" || got.Hits != 30 || !got.Start.Equal(at(0)) || !got.End.Equal(at(29)) || got.MaxScore != 0.8 {
		t.Errorf("track = %+v", got)
	}
}

func TestHops(t *testing.T) {
	cases := []struct {
		name    string
		hop     float64
		sameBit bool
	}{
		{"one body length", 40, true},
		{"just inside the gate", 58, true},
		{"two body lengths", 80, false}, // was one bird while the gate stood at 2.5
		{"far beyond the gate", 300, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var frames [][]core.Detection
			for i := 0; i < 10; i++ {
				// Alternate directions so the bird stays in a small area.
				x := 200.0
				if i%2 == 1 {
					x += c.hop
				}
				frames = append(frames, []core.Detection{det(x, 200, 40, 40, 0.7)})
			}
			tr := New("cam", DefaultOptions())
			r := run(tr, frames)
			last := r.updates[len(r.updates)-1]
			if c.sameBit {
				if len(r.ended) != 0 || !reflect.DeepEqual(ids(last), []int64{1}) {
					t.Errorf("ended %d, active %v", len(r.ended), ids(last))
				}
			} else if len(r.ended) == 0 && len(ids(last)) < 2 {
				t.Errorf("a hop beyond the gate was matched: active %v", ids(last))
			}
		})
	}
}

func TestHiddenBriefly(t *testing.T) {
	var frames [][]core.Detection
	for i := 0; i < 20; i++ {
		if i >= 8 && i < 11 { // three frames hidden
			frames = append(frames, nil)
			continue
		}
		frames = append(frames, []core.Detection{det(100, 100, 40, 40, 0.7)})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	if len(r.ended) != 0 {
		t.Fatalf("ended: %+v", r.ended)
	}
	if u := r.updates[9]; len(u.Active) != 1 || u.Active[0].Matched || u.Active[0].DetIndex != -1 {
		t.Errorf("hidden frame: %+v", u.Active)
	}
	if u := r.updates[19]; !reflect.DeepEqual(ids(u), []int64{1}) || u.Active[0].Hits != 17 {
		t.Errorf("after: %+v", u.Active)
	}
}

func TestHiddenLongerThanLost(t *testing.T) {
	var frames [][]core.Detection
	for i := 0; i < 30; i++ {
		if i >= 5 && i < 20 { // 15 frames = 3 s hidden
			frames = append(frames, nil)
			continue
		}
		frames = append(frames, []core.Detection{det(100, 100, 40, 40, 0.7)})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	if len(r.ended) != 1 {
		t.Fatalf("ended %d tracks: %+v", len(r.ended), r.ended)
	}
	e := r.ended[0]
	if e.ID != 1 || !e.End.Equal(at(4)) || !e.Start.Equal(at(0)) || e.Hits != 5 {
		t.Errorf("ended = %+v", e)
	}
	// It ends in the first frame more than Lost (2 s) after the last match:
	// the last match was frame 4 (0.8 s), so frame 15 (3.0 s) is the first.
	for i, u := range r.updates {
		if len(u.Ended) > 0 && i != 15 {
			t.Errorf("ended at frame %d, want 15", i)
		}
	}
	if got := ids(r.updates[29]); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("after return active = %v, want [2]", got)
	}
}

func TestCrossing(t *testing.T) {
	// A small bird flies right while a big one flies left, through each other.
	var frames [][]core.Detection
	for i := 0; i < 24; i++ {
		a := det(60+12*float64(i), 200, 30, 30, 0.8)
		b := det(340-12*float64(i), 205, 70, 70, 0.8)
		frames = append(frames, []core.Detection{a, b})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	for i, u := range r.updates {
		if len(u.Active) != 2 {
			t.Fatalf("frame %d: %d active", i, len(u.Active))
		}
		for _, a := range u.Active {
			// ID 1 is the first detection (small), 2 the big one.
			wantDet := int(a.ID - 1)
			if a.DetIndex != wantDet {
				t.Fatalf("frame %d: track %d took detection %d", i, a.ID, a.DetIndex)
			}
		}
	}
	if len(r.ended) != 0 {
		t.Errorf("ended: %+v", r.ended)
	}
}

func TestAssignBeatsGreedy(t *testing.T) {
	// Greedy takes the cheapest pair (row 0, col 0 at 1) and is stuck with 100
	// for row 1; the best answer is 2 + 1.
	cost := [][]float64{{1, 2}, {1, 100}}
	got := assign(cost)
	total := cost[0][got[0]] + cost[1][got[1]]
	if total != 3 {
		t.Errorf("assign = %v, total %v, want total 3", got, total)
	}
}

func TestAssignAgainstBruteForce(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for trial := 0; trial < 300; trial++ {
		n, m := 1+rng.Intn(5), 1+rng.Intn(5)
		cost := make([][]float64, n)
		for i := range cost {
			cost[i] = make([]float64, m)
			for j := range cost[i] {
				cost[i][j] = float64(rng.Intn(20))
			}
		}
		got := assign(cost)
		gotCost, matched := 0.0, 0
		seen := map[int]bool{}
		for i, j := range got {
			if j < 0 {
				continue
			}
			if seen[j] {
				t.Fatalf("column %d used twice in %v", j, got)
			}
			seen[j] = true
			gotCost += cost[i][j]
			matched++
		}
		if matched != min(n, m) {
			t.Fatalf("matched %d of %d", matched, min(n, m))
		}
		if best := brute(cost, 0, map[int]bool{}); gotCost != best {
			t.Fatalf("cost %v, brute force %v for %v", gotCost, best, cost)
		}
	}
}

// Costs as the tracker makes them: fractions, many pairs forbidden, more birds
// than a brute-force check of five could show.
func TestAssignAgainstBruteForceOnTablesLikeTheTrackers(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	for trial := 0; trial < 400; trial++ {
		n, m := 1+rng.Intn(8), 1+rng.Intn(8)
		cost := make([][]float64, n)
		for i := range cost {
			cost[i] = make([]float64, m)
			for j := range cost[i] {
				switch rng.Intn(4) {
				case 0:
					cost[i][j] = forbidden
				case 1:
					cost[i][j] = float64(rng.Intn(4)) / 4 // ties
				default:
					cost[i][j] = rng.Float64() * 3
				}
			}
		}
		got := assign(cost)
		gotCost, matched := 0.0, 0
		seen := map[int]bool{}
		for i, j := range got {
			if j < 0 {
				continue
			}
			if seen[j] {
				t.Fatalf("column %d used twice in %v", j, got)
			}
			seen[j] = true
			gotCost += cost[i][j]
			matched++
		}
		if matched != min(n, m) {
			t.Fatalf("matched %d of %d", matched, min(n, m))
		}
		if best := brute(cost, 0, map[int]bool{}); math.Abs(gotCost-best) > 1e-6 {
			t.Fatalf("cost %v, brute force %v for %v", gotCost, best, cost)
		}
		if again := assign(cost); !slices.Equal(got, again) {
			t.Fatalf("the same table gave %v and then %v", got, again)
		}
	}
}

// brute finds the cheapest way to give every row a column of its own, by
// trying them all. It needs rows <= columns; when rows outnumber columns the
// matrix is turned round first (the cheapest match of min(rows, columns) pairs
// is the same either way).
func brute(cost [][]float64, row int, used map[int]bool) float64 {
	if row == 0 && len(cost) > len(cost[0]) {
		tr := make([][]float64, len(cost[0]))
		for j := range tr {
			tr[j] = make([]float64, len(cost))
			for i := range cost {
				tr[j][i] = cost[i][j]
			}
		}
		cost = tr
	}
	if row == len(cost) {
		return 0
	}
	best := math.Inf(1)
	for j := range cost[0] {
		if used[j] {
			continue
		}
		used[j] = true
		best = math.Min(best, cost[row][j]+brute(cost, row+1, used))
		delete(used, j)
	}
	return best
}

func TestTwoBirdsSittingClose(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	var frames [][]core.Detection
	for i := 0; i < 50; i++ {
		j := func() float64 { return rng.Float64()*6 - 3 }
		frames = append(frames, []core.Detection{
			det(100+j(), 100+j(), 50, 50, 0.8),
			det(160+j(), 100+j(), 50, 50, 0.75),
		})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	for i, u := range r.updates {
		if len(u.Active) != 2 || u.Active[0].DetIndex != 0 || u.Active[1].DetIndex != 1 {
			t.Fatalf("frame %d: %+v", i, u.Active)
		}
	}
}

func TestFlickeringFalseBoxNeverConfirms(t *testing.T) {
	var frames [][]core.Detection
	for i := 0; i < 100; i++ {
		switch {
		case i%10 == 0: // one weak box every 2 s: each starts a track that expires
			frames = append(frames, []core.Detection{det(300, 300, 30, 30, 0.35)})
		case i%2 == 1: // and a box too weak to start a track at all
			frames = append(frames, []core.Detection{det(500, 100, 30, 30, 0.2)})
		default:
			frames = append(frames, nil)
		}
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	for i, u := range r.updates {
		if len(u.Active) != 0 || len(u.Ended) != 0 {
			t.Fatalf("frame %d reported %+v", i, u)
		}
	}
	tr.Flush(at(100))
	s := tr.Stats()
	if s.Confirmed != 0 || s.Started != 10 || s.Dropped != 10 {
		t.Errorf("stats = %+v", s)
	}
}

func TestOneFrameStrongDetection(t *testing.T) {
	frames := [][]core.Detection{{det(100, 100, 40, 40, 0.9)}}
	for i := 0; i < 20; i++ {
		frames = append(frames, nil)
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	if got := ids(r.updates[0]); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("not confirmed at once: %v", got)
	}
	if len(r.ended) != 1 {
		t.Fatalf("ended %d", len(r.ended))
	}
	e := r.ended[0]
	if e.Hits != 1 || !e.Start.Equal(at(0)) || !e.End.Equal(at(0)) || e.MaxScore != 0.9 {
		t.Errorf("ended = %+v", e)
	}
	// Lost is 2 s; the first frame past it is frame 11 (2.2 s).
	for i, u := range r.updates {
		if len(u.Ended) > 0 && i != 11 {
			t.Errorf("ended at frame %d, want 11", i)
		}
	}
}

func TestWeakBirdConfirmsWithTwoHits(t *testing.T) {
	frames := [][]core.Detection{
		{det(100, 100, 40, 40, 0.35)},
		{det(105, 100, 40, 40, 0.15)}, // weak, but KeepMin lets it match
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	if len(ids(r.updates[0])) != 0 || !reflect.DeepEqual(ids(r.updates[1]), []int64{1}) {
		t.Errorf("active: %v then %v", ids(r.updates[0]), ids(r.updates[1]))
	}
	// But a second hit after the window is too late.
	tr = New("cam", DefaultOptions())
	tr.Update(at(0), frames[0])
	u := tr.Update(at(0).Add(1600*time.Millisecond), frames[1][:0])
	if len(u.Active) != 0 {
		t.Errorf("confirmed with no second hit: %+v", u.Active)
	}
	u = tr.Update(at(0).Add(1700*time.Millisecond), []core.Detection{det(100, 100, 40, 40, 0.4)})
	if len(u.Active) != 0 {
		t.Errorf("late hit confirmed an expired track: %+v", u.Active)
	}
}

func TestTurningBird(t *testing.T) {
	var frames [][]core.Detection
	// Width falls from 50 to 18 as the bird turns head-on, then grows again.
	ws := []float64{50, 44, 36, 28, 22, 18, 22, 30, 40, 50}
	for _, w := range ws {
		frames = append(frames, []core.Detection{det(100, 100, w, 45, 0.7)})
	}
	tr := New("cam", DefaultOptions())
	r := run(tr, frames)
	if got := ids(r.updates[len(ws)-1]); !reflect.DeepEqual(got, []int64{1}) || len(r.ended) != 0 {
		t.Errorf("active %v ended %d", got, len(r.ended))
	}
	// A sudden jump to a box 6 times the area is not the same bird.
	tr = New("cam", DefaultOptions())
	tr.Update(at(0), []core.Detection{det(100, 100, 40, 40, 0.8)})
	u := tr.Update(at(1), []core.Detection{det(100, 100, 98, 98, 0.8)})
	if len(u.Active) != 2 || u.Active[0].Matched {
		t.Errorf("size limit not applied: %+v", u.Active)
	}
}

func TestStillObject(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	tr := New("cam", DefaultOptions())
	var stillAt int = -1
	for i := 0; i < 700; i++ { // 140 s
		j := func() float64 { return rng.Float64()*4 - 2 }
		u := tr.Update(at(i), []core.Detection{det(300+j(), 300+j(), 60, 40, 0.7)})
		if len(u.Active) != 1 || len(u.Ended) != 0 {
			t.Fatalf("frame %d: %+v", i, u)
		}
		if u.Active[0].Still && stillAt < 0 {
			stillAt = i
		}
		if !u.Active[0].Still && stillAt >= 0 {
			t.Fatalf("Still switched off at frame %d", i)
		}
	}
	if stillAt != 600 { // 120 s after the first frame
		t.Errorf("marked still at frame %d, want 600", stillAt)
	}
	// A bird that moves is not still, and moving resets the clock.
	tr = New("cam", DefaultOptions())
	for i := 0; i < 700; i++ {
		x := 300.0
		if i%300 == 299 {
			x = 400
		}
		u := tr.Update(at(i), []core.Detection{det(x, 300, 60, 40, 0.7)})
		if u.Active[0].Still && i < 600 {
			t.Fatalf("a track that moved was marked still at frame %d", i)
		}
	}
}

func TestFlush(t *testing.T) {
	tr := New("cam", DefaultOptions())
	tr.Update(at(0), []core.Detection{det(100, 100, 40, 40, 0.9), det(400, 100, 40, 40, 0.9), det(250, 300, 40, 40, 0.35)})
	tr.Update(at(1), []core.Detection{det(100, 100, 40, 40, 0.9), det(400, 100, 40, 40, 0.9)})
	got := tr.Flush(at(2))
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 || got[0].Hits != 2 || !got[0].End.Equal(at(1)) {
		t.Fatalf("flush = %+v", got)
	}
	if again := tr.Flush(at(3)); len(again) != 0 {
		t.Errorf("second flush gave %+v", again)
	}
	// IDs are not reused after a flush.
	u := tr.Update(at(4), []core.Detection{det(100, 100, 40, 40, 0.9)})
	if !reflect.DeepEqual(ids(u), []int64{3}) {
		t.Errorf("id after flush = %v", ids(u))
	}
	if s := tr.Stats(); s.Dropped != 1 || s.Confirmed != 3 || s.Ended != 2 {
		t.Errorf("stats = %+v", s)
	}
}

func randomFrames(seed int64) [][]core.Detection {
	rng := rand.New(rand.NewSource(seed))
	var frames [][]core.Detection
	for i := 0; i < 300; i++ {
		var f []core.Detection
		for b := 0; b < rng.Intn(4); b++ {
			f = append(f, det(rng.Float64()*600, rng.Float64()*400, 20+rng.Float64()*60, 20+rng.Float64()*60, 0.05+rng.Float64()*0.9))
		}
		frames = append(frames, f)
	}
	return frames
}

func TestDeterministic(t *testing.T) {
	a := run(New("cam", DefaultOptions()), randomFrames(11))
	b := run(New("cam", DefaultOptions()), randomFrames(11))
	if !reflect.DeepEqual(a, b) {
		t.Error("two runs over the same input differ")
	}
	if len(a.ended) == 0 {
		t.Error("the random input produced no tracks; the test proves nothing")
	}
}

func TestIDsCountUpWithoutReuse(t *testing.T) {
	r := run(New("cam", DefaultOptions()), randomFrames(12))
	seen := map[int64]bool{}
	allIDs := map[int64]bool{}
	var maxID int64
	for _, u := range r.updates {
		for _, a := range u.Active {
			allIDs[a.ID] = true
			maxID = max(maxID, a.ID)
		}
		for _, e := range u.Ended {
			if seen[e.ID] {
				t.Fatalf("id %d ended twice", e.ID)
			}
			seen[e.ID] = true
		}
	}
	if maxID < 2 {
		t.Fatal("too few tracks for the test to mean anything")
	}
	// IDs are given at confirmation, so there are no gaps.
	for id := int64(1); id <= maxID; id++ {
		if !allIDs[id] {
			t.Errorf("id %d never appeared", id)
		}
	}
}

func TestTimeBackwardsAndEqual(t *testing.T) {
	tr := New("cam", DefaultOptions())
	d := []core.Detection{det(100, 100, 40, 40, 0.9)}
	tr.Update(at(10), d)
	// Equal time: an ordinary frame, matched.
	u := tr.Update(at(10), d)
	if len(u.Active) != 1 || !u.Active[0].Matched || u.Active[0].Hits != 2 {
		t.Errorf("equal time: %+v", u.Active)
	}
	// Earlier time: treated as the latest time seen; nothing breaks.
	u = tr.Update(at(3), d)
	if len(u.Active) != 1 || u.Active[0].Hits != 3 || u.Active[0].Age != 0 {
		t.Errorf("backwards: %+v", u.Active)
	}
	end := tr.Flush(at(1))
	if len(end) != 1 || !end[0].End.Equal(at(10)) || end[0].End.Before(end[0].Start) {
		t.Errorf("flush after backwards time: %+v", end)
	}
}

func TestBadDetectionsAreIgnored(t *testing.T) {
	tr := New("cam", DefaultOptions())
	nan := math.NaN()
	u := tr.Update(at(0), []core.Detection{
		{Box: core.Box{nan, 0, 10, 10}, Score: 0.9},
		{Box: core.Box{10, 10, 10, 20}, Score: 0.9},
		{Box: core.Box{0, 0, 10, 10}, Score: nan},
		{Box: core.Box{0, 0, 10, 10}, Score: 0.05},
	})
	if len(u.Active) != 0 || tr.Stats().Ignored != 4 {
		t.Errorf("active %v stats %+v", u.Active, tr.Stats())
	}
}

func TestLiveAndOldestStart(t *testing.T) {
	tr := New("cam", DefaultOptions())
	if _, ok := tr.OldestStart(); ok || tr.Live() != 0 {
		t.Fatal("a new tracker has live tracks")
	}
	// A weak box starts a tentative track: it is live and has a start.
	tr.Update(at(0), []core.Detection{det(100, 100, 40, 40, 0.35)})
	if s, ok := tr.OldestStart(); tr.Live() != 1 || !ok || !s.Equal(at(0)) {
		t.Errorf("tentative: live %d, start %v %v", tr.Live(), s, ok)
	}
	// A strong box elsewhere starts a confirmed track, later.
	tr.Update(at(2), []core.Detection{det(400, 300, 40, 40, 0.9)})
	if s, _ := tr.OldestStart(); tr.Live() != 2 || !s.Equal(at(0)) {
		t.Errorf("two: live %d, start %v", tr.Live(), s)
	}
	// The tentative one expires after the window (1.5 s): frame 8 is 1.6 s on.
	tr.Update(at(8), nil)
	if s, _ := tr.OldestStart(); tr.Live() != 1 || !s.Equal(at(2)) {
		t.Errorf("after expiry: live %d, start %v", tr.Live(), s)
	}
	tr.Flush(at(9))
	if _, ok := tr.OldestStart(); ok || tr.Live() != 0 {
		t.Error("live tracks after flush")
	}
}

// A bird leaves and, within the two seconds a track is kept, another lands two
// body lengths away. With the gap gate that is a second bird; a bird that only
// went unseen for a moment and is still on its perch stays the same bird, and so
// does one that hops from frame to frame.
func TestAfterAGapOnlyABirdInItsPlaceIsTheSameBird(t *testing.T) {
	frames := func(backX float64) [][]core.Detection {
		var f [][]core.Detection
		for i := 0; i < 20; i++ {
			switch {
			case i < 8:
				f = append(f, []core.Detection{det(100, 100, 40, 40, 0.7)})
			case i < 12: // four frames with no box: 1.0 s since the last match
				f = append(f, nil)
			default:
				f = append(f, []core.Detection{det(backX, 100, 40, 40, 0.7)})
			}
		}
		return f
	}
	o := DefaultOptions()
	o.GateCentre, o.GateGap = 2.5, 0.5

	// Two body lengths away after the gap: a new bird.
	r := run(New("cam", o), frames(180))
	if got := ids(r.updates[19]); !reflect.DeepEqual(got, []int64{1, 2}) && !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("another place after a gap: tracks %v, want a second bird", got)
	}
	// Without the gap gate the same boxes are one bird (the old behaviour).
	wide := DefaultOptions()
	wide.GateCentre, wide.GateGap = 2.5, -1
	r = run(New("cam", wide), frames(180))
	if got := ids(r.updates[19]); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("no gap gate: tracks %v, want one", got)
	}
	// Still on its perch after the gap: the same bird.
	r = run(New("cam", o), frames(105))
	if got := ids(r.updates[19]); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("same place after a gap: tracks %v, want one", got)
	}
	// Hopping two body lengths from one frame to the next is not a gap.
	var hop [][]core.Detection
	for i := 0; i < 12; i++ {
		hop = append(hop, []core.Detection{det(100+float64(i)*80, 100, 40, 40, 0.7)})
	}
	r = run(New("cam", o), hop)
	if got := ids(r.updates[11]); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("hops: tracks %v, want one", got)
	}
}
