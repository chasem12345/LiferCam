package birdid

import "math"

// This file is the box arithmetic of LiferList's pipeline.ts: clipping, the
// box pick, and the inside share. Same steps, same order, same rounding: the
// thresholds were tuned against them. LiferCull's rule for further boxes and
// its drawn-box conversions are left out; LiferCam does not need them.

// ClipBox clips a detector box to the picture and reports false when no area
// is left (a box wholly outside, or a line).
func ClipBox(b Box, width, height int) (Box, bool) {
	x0, y0 := math.Max(0, b[0]), math.Max(0, b[1])
	x1, y1 := math.Min(float64(width), b[2]), math.Min(float64(height), b[3])
	if !(math.Max(0, x1-x0)*math.Max(0, y1-y0) > 0) {
		return Box{}, false
	}
	return Box{x0, y0, x1, y1}, true
}

func boxArea(b Box) float64 {
	return math.Max(0, b[2]-b[0]) * math.Max(0, b[3]-b[1])
}

// PickBox returns the LARGEST box scoring at least thr, clipped to the
// picture, not the best scoring one: the subject is the big bird and a small
// one behind it may score higher. A box with no area left after clipping never
// wins and ties keep the first. The bool is false when there is no such box.
func PickBox(dets []Detection, width, height int, thr float64) (Detection, bool) {
	var best Detection
	bestArea := 0.0
	found := false
	for _, d := range dets {
		if d.Score < thr {
			continue
		}
		c, ok := ClipBox(d.Box, width, height)
		if !ok {
			continue
		}
		if a := boxArea(c); !found || a > bestArea {
			best, bestArea, found = Detection{Score: d.Score, Box: c}, a, true
		}
	}
	return best, found
}

// InsideShare is the share (0..1) of b's own area that lies inside k; 0 for a
// b with no area.
func InsideShare(b, k Box) float64 {
	area := (b[2] - b[0]) * (b[3] - b[1])
	if !(area > 0) {
		return 0
	}
	inter := math.Max(0, math.Min(b[2], k[2])-math.Max(b[0], k[0])) * math.Max(0, math.Min(b[3], k[3])-math.Max(b[1], k[1]))
	return inter / area
}
