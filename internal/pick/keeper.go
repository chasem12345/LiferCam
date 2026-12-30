package pick

import (
	"math"
	"sort"
	"time"

	"lifercam/internal/core"
)

// Options are the tuning numbers of a Keeper. Start from DefaultOptions. New
// replaces a number that must be positive but is not by its default (so a
// zero Options value works).
//
// The quality of a shot is
//
//	base = (WSize*size + WScore*score + WSharp*sharp) / (WSize+WScore+WSharp)
//	Quality = base * edge * aspect
//
// where
//
//	size   = min(L/SizeFull, 1) + SizeOver*clamp(L/SizeFull - 1, 0, 2)
//	         L is the box's longer side in pixels. Up to SizeFull (300) pixels
//	         size grows in a straight line; beyond it only SizeOver (0.1) as
//	         fast, because the namer shrinks every crop to 224 pixels, so a
//	         bigger bird adds little.
//	score  = the finder's score, clamped to 0..1
//	sharp  = c/(c+SharpHalf) with c = min(Sharp, SharpCap): 0 for a flat
//	         picture, 0.5 at SharpHalf, always below 1. The cap keeps one
//	         extreme value from dominating and gives Want a provable ceiling.
//	edge   = EdgePenalty (0.6) when the box is within EdgeMargin (2) pixels of
//	         a frame edge, since the bird is then probably cut off; else 1
//	aspect = AspectPenalty (0.6) when the longer side is more than MaxAspect
//	         (3) times the shorter, which is a wing or a tail and not a bird;
//	         else 1
type Options struct {
	// Keep is how many shots are kept. Default 3.
	Keep int
	// MinGap: shots at least this far apart in time are preferred. A new shot
	// closer than MinGap to a kept one can replace only that one, and only
	// when it is better. Default 700 ms.
	MinGap time.Duration

	WSize, WScore, WSharp float64 // weights; defaults 0.35, 0.25, 0.40
	SizeFull              float64 // default 300 pixels
	SizeOver              float64 // default 0.1
	SharpHalf             float64 // default 60 (Laplacian variance, see Sharpness)
	SharpCap              float64 // default 400
	EdgeMargin            float64 // default 2 pixels
	EdgePenalty           float64 // default 0.6
	MaxAspect             float64 // default 3
	AspectPenalty         float64 // default 0.6
}

// DefaultOptions returns the documented defaults. They are first guesses to
// be tuned against real footage.
func DefaultOptions() Options {
	return Options{
		Keep: 3, MinGap: 700 * time.Millisecond,
		WSize: 0.35, WScore: 0.25, WSharp: 0.40,
		SizeFull: 300, SizeOver: 0.1,
		SharpHalf: 60, SharpCap: 400,
		EdgeMargin: 2, EdgePenalty: 0.6,
		MaxAspect: 3, AspectPenalty: 0.6,
	}
}

func (o Options) fixed() Options {
	d := DefaultOptions()
	if o.Keep <= 0 {
		o.Keep = d.Keep
	}
	if o.MinGap <= 0 {
		o.MinGap = d.MinGap
	}
	if !(o.WSize+o.WScore+o.WSharp > 0) || o.WSize < 0 || o.WScore < 0 || o.WSharp < 0 {
		o.WSize, o.WScore, o.WSharp = d.WSize, d.WScore, d.WSharp
	}
	if !(o.SizeFull > 0) {
		o.SizeFull = d.SizeFull
	}
	if o.SizeOver < 0 {
		o.SizeOver = 0
	}
	if !(o.SharpHalf > 0) {
		o.SharpHalf = d.SharpHalf
	}
	if !(o.SharpCap > 0) {
		o.SharpCap = d.SharpCap
	}
	if o.EdgeMargin < 0 {
		o.EdgeMargin = 0
	}
	if !(o.EdgePenalty > 0) {
		o.EdgePenalty = d.EdgePenalty
	}
	if !(o.MaxAspect > 1) {
		o.MaxAspect = d.MaxAspect
	}
	if !(o.AspectPenalty > 0) {
		o.AspectPenalty = d.AspectPenalty
	}
	return o
}

// Keeper keeps the best few shots of one track. It is not safe for concurrent
// use.
type Keeper struct {
	o     Options
	shots []core.Shot
}

// NewKeeper makes an empty Keeper.
func NewKeeper(o Options) *Keeper { return &Keeper{o: o.fixed()} }

func clamp01(x float64) float64 {
	if !(x > 0) { // also catches NaN
		return 0
	}
	return math.Min(x, 1)
}

// quality is the formula in Options' comment, with the sharpness term given.
func (k *Keeper) quality(box core.Box, score, sharpTerm float64, frameW, frameH int) float64 {
	o := &k.o
	long, short := math.Max(box.W(), box.H()), math.Min(box.W(), box.H())
	s := long / o.SizeFull
	size := math.Min(s, 1) + o.SizeOver*math.Min(math.Max(s-1, 0), 2)
	base := (o.WSize*size + o.WScore*clamp01(score) + o.WSharp*sharpTerm) / (o.WSize + o.WScore + o.WSharp)
	edge := 1.0
	if box[0] <= o.EdgeMargin || box[1] <= o.EdgeMargin ||
		box[2] >= float64(frameW)-o.EdgeMargin || box[3] >= float64(frameH)-o.EdgeMargin {
		edge = o.EdgePenalty
	}
	aspect := 1.0
	if short <= 0 || long/short > o.MaxAspect {
		aspect = o.AspectPenalty
	}
	return base * edge * aspect
}

func (k *Keeper) sharpTerm(sharp float64) float64 {
	c := math.Min(math.Max(sharp, 0), k.o.SharpCap)
	if math.IsNaN(sharp) {
		c = 0
	}
	return c / (c + k.o.SharpHalf)
}

// decide says what would happen to a shot of quality q taken at time t:
// whether it would be kept and which kept shot (index) it would replace, or
// -1 when it just joins. The rule, in order:
//
//  1. A kept shot closer than MinGap in time is "near". With exactly one near
//     shot the new one replaces it if it is better, else is dropped. With two
//     or more it is dropped: it lies between moments that are already held.
//  2. With none near, it joins when there is room.
//  3. With none near and no room, it replaces the worst kept shot if it is
//     better than that.
//
// "Better" is strictly greater, so an equal shot never displaces a kept one.
// Every outcome gets only easier as q rises, which is what lets Want use an
// upper bound for q.
func (k *Keeper) decide(t time.Time, q float64) (keep bool, replace int) {
	near, nearIdx := 0, -1
	for i := range k.shots {
		d := t.Sub(k.shots[i].Time)
		if d < 0 {
			d = -d
		}
		if d < k.o.MinGap {
			near++
			nearIdx = i
		}
	}
	switch {
	case near == 1:
		return q > k.shots[nearIdx].Quality, nearIdx
	case near > 1:
		return false, -1
	case len(k.shots) < k.o.Keep:
		return true, -1
	}
	worst := 0
	for i := range k.shots {
		if k.shots[i].Quality < k.shots[worst].Quality {
			worst = i
		}
	}
	return q > k.shots[worst].Quality, worst
}

// Want says, cheaply and before any pixels are cut, whether a frame in which
// the bird was found as det at time t could enter the kept set. It scores the
// frame with the best sharpness it could possibly have (SharpCap), so it never
// says false for a shot Offer would keep; it may say true for a shot that then
// turns out too soft. The frame's size is needed for the edge penalty.
func (k *Keeper) Want(t time.Time, det core.Detection, frameW, frameH int) bool {
	q := k.quality(det.Box, det.Score, k.sharpTerm(k.o.SharpCap), frameW, frameH)
	keep, _ := k.decide(t, q)
	return keep
}

// Offer gives the Keeper a cut shot. If shot.Sharp is zero it is measured
// from shot.Crop (when there is one); Quality is always set. Offer reports
// whether the shot was kept.
func (k *Keeper) Offer(shot core.Shot) bool {
	if shot.Sharp == 0 && shot.Crop != nil {
		shot.Sharp = Sharpness(shot.Crop)
	}
	shot.Quality = k.quality(shot.Box, shot.Score, k.sharpTerm(shot.Sharp), shot.FrameW, shot.FrameH)
	keep, i := k.decide(shot.Time, shot.Quality)
	if !keep {
		return false
	}
	if i >= 0 {
		k.shots[i] = shot
	} else {
		k.shots = append(k.shots, shot)
	}
	return true
}

// Shots returns the kept shots, best first (equal quality: earlier first). The
// slice is a copy; the crops are shared.
func (k *Keeper) Shots() []core.Shot {
	out := append([]core.Shot(nil), k.shots...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Quality != out[j].Quality {
			return out[i].Quality > out[j].Quality
		}
		return out[i].Time.Before(out[j].Time)
	})
	return out
}
