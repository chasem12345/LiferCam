// Package track follows birds from frame to frame.
//
// The bird finder gives boxes a few times a second with no memory of earlier
// frames. A Tracker links those boxes into tracks, so that one bird that hops,
// turns, hides behind the feeder for a moment and comes back is still one
// bird. A track is the unit the namer and the visit builder work with.
//
// The Tracker is deterministic: it reads no clock and uses no random numbers;
// time arrives as an argument, so a replay of the same footage always gives
// the same tracks.
package track

import (
	"math"
	"sort"
	"time"

	"lifercam/internal/core"
)

// Options are the tuning numbers of a Tracker. Start from DefaultOptions and
// change what you need. New falls back to the default for any number that
// must be positive but is not (so a zero Options value still works); the
// two cost weights may be zero.
type Options struct {
	// NewMin is the lowest score that may start a track. A weaker box can
	// still join a track that exists. Default 0.30.
	NewMin float64
	// ConfirmScore: a new track whose box scores at least this is confirmed at
	// once. Default 0.60.
	ConfirmScore float64
	// KeepMin is the lowest score a box may have and still be used at all.
	// Weaker boxes are ignored. Default 0.10.
	KeepMin float64
	// ConfirmHits boxes within ConfirmWindow confirm a track that did not
	// score ConfirmScore. Defaults 2 and 1.5 s. A track not confirmed within
	// the window vanishes without a trace (see Stats.Dropped).
	ConfirmHits   int
	ConfirmWindow time.Duration
	// Lost is how long a confirmed track may go without a match before it is
	// ended. Its End is the time of its last match. Default 2 s.
	Lost time.Duration

	// GateCentre: a box is a candidate for a track when its centre is at most
	// GateCentre times the larger of the two boxes' longer sides away from the
	// track's last box (default 1.5), or when the two boxes overlap by more
	// than GateIoU (default 0.1). Birds hop between frames, so the gate cannot
	// be tight; but at 2.5, where it stood first, one sighting in six held
	// pictures of two birds (pictures two or more bird sizes apart, measured on
	// a recorded day), and at 1.5 with GateGap 0.5 it is one in thirty, with
	// more sightings named surely (73% at 0.9 or more, from 63%).
	GateCentre float64
	GateIoU    float64
	// GateGap and GapAfter: a track that has gone without a match for longer
	// than GapAfter (default 0.45 s, one missed frame at 5 frames a second) is
	// held to the tighter centre gate GateGap. A bird the finder missed for a
	// moment is still where it was; a box that turns up somewhere else after a
	// gap is more likely the next bird landing than the same bird hopping, and
	// one sighting must never hold two birds. Default 0.5; below zero leaves
	// GateCentre in force whatever the gap.
	GateGap  float64
	GapAfter time.Duration
	// MaxSizeRatio is the largest allowed ratio between the areas of the two
	// boxes. A bird that turns changes shape, but a box ten times larger is
	// another thing. Default 4.
	MaxSizeRatio float64
	// DistWeight and SizeWeight set how much the centre distance (in box
	// sizes) and the size change count in the matching cost next to the
	// overlap, which counts 1 - IoU. Defaults 0.5 and 0.25. Negative means 0.
	DistWeight float64
	SizeWeight float64

	// StillAfter and StillFrac: a confirmed track whose centre has stayed
	// within StillFrac (default 0.15) of its box size of one spot for
	// StillAfter (default 120 s) is marked Still: a decoy, a feeder part, a
	// stuffed owl.
	StillAfter time.Duration
	StillFrac  float64
}

// DefaultOptions returns the documented defaults.
func DefaultOptions() Options {
	return Options{
		NewMin:        0.30,
		ConfirmScore:  0.60,
		KeepMin:       0.10,
		ConfirmHits:   2,
		ConfirmWindow: 1500 * time.Millisecond,
		Lost:          2 * time.Second,
		GateCentre:    1.5,
		GateGap:       0.5,
		GateIoU:       0.1,
		MaxSizeRatio:  4,
		DistWeight:    0.5,
		SizeWeight:    0.25,
		StillAfter:    120 * time.Second,
		StillFrac:     0.15,
	}
}

func (o Options) fixed() Options {
	d := DefaultOptions()
	if !(o.NewMin > 0) {
		o.NewMin = d.NewMin
	}
	if !(o.ConfirmScore > 0) {
		o.ConfirmScore = d.ConfirmScore
	}
	if !(o.KeepMin > 0) {
		o.KeepMin = d.KeepMin
	}
	if o.ConfirmHits <= 0 {
		o.ConfirmHits = d.ConfirmHits
	}
	if o.ConfirmWindow <= 0 {
		o.ConfirmWindow = d.ConfirmWindow
	}
	if o.Lost <= 0 {
		o.Lost = d.Lost
	}
	if o.GapAfter <= 0 {
		o.GapAfter = 450 * time.Millisecond
	}
	if !(o.GateCentre > 0) {
		o.GateCentre = d.GateCentre
	}
	switch {
	case o.GateGap == 0:
		o.GateGap = d.GateGap
	case o.GateGap < 0:
		o.GateGap = 0 // off
	}
	if o.GateGap > o.GateCentre {
		o.GateGap = 0
	}
	if !(o.GateIoU > 0) {
		o.GateIoU = d.GateIoU
	}
	if !(o.MaxSizeRatio > 1) {
		o.MaxSizeRatio = d.MaxSizeRatio
	}
	if o.DistWeight < 0 {
		o.DistWeight = 0
	}
	if o.SizeWeight < 0 {
		o.SizeWeight = 0
	}
	if o.StillAfter <= 0 {
		o.StillAfter = d.StillAfter
	}
	if !(o.StillFrac > 0) {
		o.StillFrac = d.StillFrac
	}
	return o
}

// Active is a confirmed track that is alive after a frame.
type Active struct {
	ID    int64
	Box   core.Box // its latest box (from its last match, which may be older than this frame)
	Score float64  // the score of that box
	// Matched says the track was found in this very frame; DetIndex is then
	// the index of its detection in the slice given to Update, else -1.
	Matched  bool
	DetIndex int
	Age      time.Duration // time since the track's first hit
	Hits     int
	// Still is set when the track has not moved for Options.StillAfter. The
	// track is not ended; the caller decides what to do with it (usually:
	// do not name it, do not count it, keep it out of the oldest-alive time
	// it gives the visit builder). Still is a field of Active, not of
	// core.Track, so a caller that wants it on a finished track must note
	// it from the last Update in which the track was alive.
	Still bool
}

// Update is what one frame did.
type Update struct {
	Active []Active     // confirmed tracks alive after this frame, by ID
	Ended  []core.Track // tracks that finished at this call, by ID
}

// Stats counts what the Tracker has done, to tune it against real footage.
type Stats struct {
	Started   int // tentative tracks started
	Dropped   int // tentative tracks that were never confirmed
	Confirmed int // tracks confirmed (the highest ID given)
	Ended     int // confirmed tracks ended
	Ignored   int // boxes thrown away: below KeepMin, not a number, or empty
}

// Tracker follows the birds of one camera. It is not safe for concurrent use.
type Tracker struct {
	camera string
	o      Options
	tracks []*trk // alive tracks, tentative and confirmed, in creation order
	nextID int64
	last   time.Time
	seen   bool
	stats  Stats
}

type trk struct {
	id        int64 // 0 while tentative
	start     time.Time
	lastMatch time.Time
	box       core.Box
	score     float64
	maxScore  float64
	hits      int
	matched   bool
	detIdx    int
	anchorX   float64
	anchorY   float64
	anchorT   time.Time
	still     bool
}

// New makes a Tracker for one camera.
func New(camera string, o Options) *Tracker {
	return NewAfter(camera, o, 0)
}

// NewAfter makes a Tracker whose first track gets the number after lastID. A
// camera that is started again in the same run uses it, so that its new tracks
// do not take the numbers of the ones it saved before.
func NewAfter(camera string, o Options, lastID int64) *Tracker {
	return &Tracker{camera: camera, o: o.fixed(), nextID: max(lastID, 0) + 1}
}

// Live is how many tracks are alive right now, tentative ones included. A
// caller keeps the bird finder running while it is above zero, so a tentative
// track gets its chance to be confirmed. Tracks that ran out of time but have
// not yet been ended by an Update call still count: expiry happens inside
// Update, as the clock only moves then.
func (tr *Tracker) Live() int { return len(tr.tracks) }

// Boxes is where each of those birds, confirmed or not, was last seen.
func (tr *Tracker) Boxes() []core.Box {
	out := make([]core.Box, len(tr.tracks))
	for i, k := range tr.tracks {
		out[i] = k.box
	}
	return out
}

// OldestStart is the earliest Start among the tracks alive right now,
// tentative ones included, and false when none is alive. It is what the visit
// builder's Tick wants as oldestAliveStart. It counts Still tracks too: a
// caller that ignores decoys should not hand a Still track's start on (the
// Active list of the last Update says which are Still).
func (tr *Tracker) OldestStart() (time.Time, bool) {
	var oldest time.Time
	for i, k := range tr.tracks {
		if i == 0 || k.start.Before(oldest) {
			oldest = k.start
		}
	}
	return oldest, len(tr.tracks) > 0
}

// Stats returns the counters so far.
func (tr *Tracker) Stats() Stats { return tr.stats }

// advance returns the time to use for this call. Time never goes back: a
// call whose time is earlier than an earlier call's is handled as if it had
// the earlier call's time (so nothing expires and nothing is reordered); an
// equal time is an ordinary frame with no time passing.
func (tr *Tracker) advance(t time.Time) time.Time {
	if tr.seen && t.Before(tr.last) {
		return tr.last
	}
	tr.seen = true
	tr.last = t
	return t
}

func validBox(b core.Box) bool {
	for _, v := range b {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return b[2] > b[0] && b[3] > b[1]
}

func longer(b core.Box) float64 { return math.Max(b.W(), b.H()) }

// cost is the price of giving a detection to a track, or forbidden.
func (tr *Tracker) cost(a, b core.Box, gap time.Duration) float64 {
	o := &tr.o
	gate := o.GateCentre
	if o.GateGap > 0 && gap > o.GapAfter {
		gate = o.GateGap
	}
	s := math.Max(longer(a), longer(b))
	ax, ay := a.Centre()
	bx, by := b.Centre()
	d := math.Hypot(ax-bx, ay-by)
	iou := core.IoU(a, b)
	if !(d <= gate*s || iou > o.GateIoU) {
		return forbidden
	}
	aa, ba := a.Area(), b.Area()
	ratio := math.Max(aa, ba) / math.Min(aa, ba)
	if ratio > o.MaxSizeRatio {
		return forbidden
	}
	return (1 - iou) + o.DistWeight*d/s + o.SizeWeight*math.Log(ratio)/math.Log(o.MaxSizeRatio)
}

// Update takes the boxes the finder found in one frame taken at time t and
// returns the state of the tracks. Boxes below KeepMin, with a coordinate
// that is not a number, or with no area are ignored. Time going backwards is
// handled as described at advance.
func (tr *Tracker) Update(t time.Time, dets []core.Detection) Update {
	t = tr.advance(t)
	var up Update

	// 1. Let tracks that ran out of time go before matching, so that a bird
	// back after longer than Lost is a new track and not a stretched old one.
	alive := tr.tracks[:0]
	for _, k := range tr.tracks {
		switch {
		case k.id != 0 && t.Sub(k.lastMatch) > tr.o.Lost:
			up.Ended = append(up.Ended, tr.finish(k))
		case k.id == 0 && t.Sub(k.start) > tr.o.ConfirmWindow:
			tr.stats.Dropped++
		default:
			alive = append(alive, k)
		}
	}
	tr.tracks = alive

	// 2. Match boxes to tracks.
	var use []int
	for i, d := range dets {
		if !(d.Score >= tr.o.KeepMin) || !validBox(d.Box) {
			tr.stats.Ignored++
			continue
		}
		use = append(use, i)
	}
	for _, k := range tr.tracks {
		k.matched, k.detIdx = false, -1
	}
	taken := make([]bool, len(dets))
	if len(tr.tracks) > 0 && len(use) > 0 {
		m := make([][]float64, len(tr.tracks))
		for i, k := range tr.tracks {
			m[i] = make([]float64, len(use))
			for j, di := range use {
				m[i][j] = tr.cost(k.box, dets[di].Box, t.Sub(k.lastMatch))
			}
		}
		for i, j := range assign(m) {
			if j < 0 || m[i][j] >= forbidden {
				continue
			}
			di := use[j]
			k := tr.tracks[i]
			taken[di] = true
			tr.hit(k, t, dets[di], di)
		}
	}

	// 3. Unmatched strong enough boxes start tracks.
	for _, di := range use {
		if taken[di] || dets[di].Score < tr.o.NewMin {
			continue
		}
		k := &trk{start: t}
		tr.stats.Started++
		tr.hit(k, t, dets[di], di)
		tr.tracks = append(tr.tracks, k)
	}

	// 4. Confirm, update stillness, report.
	for _, k := range tr.tracks {
		if k.id == 0 {
			continue
		}
		up.Active = append(up.Active, Active{
			ID: k.id, Box: k.box, Score: k.score, Matched: k.matched, DetIndex: k.detIdx,
			Age: t.Sub(k.start), Hits: k.hits, Still: k.still,
		})
	}
	sort.Slice(up.Active, func(i, j int) bool { return up.Active[i].ID < up.Active[j].ID })
	sort.Slice(up.Ended, func(i, j int) bool { return up.Ended[i].ID < up.Ended[j].ID })
	return up
}

// hit records a match of detection d (index di) with track k at time t, and
// confirms the track and updates its stillness.
func (tr *Tracker) hit(k *trk, t time.Time, d core.Detection, di int) {
	k.hits++
	k.matched, k.detIdx = true, di
	k.lastMatch = t
	k.box, k.score = d.Box, d.Score
	if d.Score > k.maxScore {
		k.maxScore = d.Score
	}
	if k.id == 0 && (d.Score >= tr.o.ConfirmScore || k.hits >= tr.o.ConfirmHits) {
		k.id = tr.nextID
		tr.nextID++
		tr.stats.Confirmed++
		k.anchorT = t
		k.anchorX, k.anchorY = d.Box.Centre()
	}
	if k.id == 0 {
		return
	}
	x, y := d.Box.Centre()
	if math.Hypot(x-k.anchorX, y-k.anchorY) > tr.o.StillFrac*longer(d.Box) {
		k.anchorX, k.anchorY, k.anchorT = x, y, t
		k.still = false
	} else if t.Sub(k.anchorT) >= tr.o.StillAfter {
		k.still = true
	}
}

func (tr *Tracker) finish(k *trk) core.Track {
	tr.stats.Ended++
	return core.Track{
		ID: k.id, Camera: tr.camera, Start: k.start, End: k.lastMatch,
		Hits: k.hits, MaxScore: k.maxScore,
	}
}

// Flush ends every track still alive (shutdown, end of a replay). Each ends at
// the time of its last match; t only moves the clock forward. Tentative tracks
// vanish and are counted as dropped. After Flush the Tracker is empty but
// keeps counting IDs up.
func (tr *Tracker) Flush(t time.Time) []core.Track {
	tr.advance(t)
	var out []core.Track
	for _, k := range tr.tracks {
		if k.id == 0 {
			tr.stats.Dropped++
			continue
		}
		out = append(out, tr.finish(k))
	}
	tr.tracks = nil
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
