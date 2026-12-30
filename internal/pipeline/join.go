package pipeline

// A camera with several windows has the finder look once at each, so a bird
// where two windows overlap is found twice. It has to be one bird again before
// the tracker sees it.

import (
	"cmp"
	"slices"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/motion"
)

const (
	// joinIoU and joinCover say when two windows' boxes are of one bird: they
	// overlap this much, or one covers this much of the other.
	joinIoU   = 0.5
	joinCover = 0.7
	// edgeSlack is how close to its window's edge, in finder pixels, a box is
	// taken to touch it.
	edgeSlack = 2.0
)

// viewState is what the frame loop remembers about one window.
type viewState struct {
	mot                            *motion.Detector
	holdUntil, lastFind, lastFound time.Time // lastFound: when the finder last found anything here
}

// windowOf is the part of a frame w by h that a finder picture shows.
func windowOf(v core.View, w, h int) core.Box {
	vw, vh := v.Covered(w, h)
	return core.Box{v.OffX, v.OffY, v.OffX + float64(vw)/v.Scale, v.OffY + float64(vh)/v.Scale}
}

// nearAny says whether any of the boxes is in the window, or within its own
// longer side of it: a bird can move that far before the next frame.
func nearAny(boxes []core.Box, window core.Box) bool {
	for _, b := range boxes {
		m := max(b.W(), b.H())
		if b[0] < window[2]+m && b[2] > window[0]-m && b[1] < window[3]+m && b[3] > window[1]-m {
			return true
		}
	}
	return false
}

// cutByWindow says whether a box reaches an edge of its window, so that it may
// hold only part of the bird. An edge that is also the picture's own does not
// count: no window shows more there.
func cutByWindow(b, window core.Box, w, h int, slack float64) bool {
	return window[0] > slack && b[0] <= window[0]+slack ||
		window[1] > slack && b[1] <= window[1]+slack ||
		window[2] < float64(w)-slack && b[2] >= window[2]-slack ||
		window[3] < float64(h)-slack && b[3] >= window[3]-slack
}

// seen is one box as one window showed it.
type seen struct {
	core.Detection
	view int
	cut  bool // by its window's edge
}

func sameBird(a, b core.Box) bool {
	if core.IoU(a, b) >= joinIoU {
		return true
	}
	both := core.Box{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
	least := min(a.Area(), b.Area())
	return least > 0 && both.Area() >= joinCover*least
}

// join makes one detection of each bird that more than one window showed, and
// says how many boxes it left out. A box that its window did not cut is kept
// before one it did, then the higher score. Two boxes of one window are never
// joined: the finder has already told them apart. What is kept stays in the
// order it came.
func join(found []seen) (dets []core.Detection, left int) {
	best := make([]int, len(found))
	for i := range best {
		best[i] = i
	}
	slices.SortStableFunc(best, func(a, b int) int {
		x, y := found[a], found[b]
		if x.cut != y.cut {
			if y.cut {
				return -1
			}
			return 1
		}
		return cmp.Compare(y.Score, x.Score)
	})
	drop := make([]bool, len(found))
	var kept []int
	for _, i := range best {
		for _, k := range kept {
			if found[k].view != found[i].view && sameBird(found[k].Box, found[i].Box) {
				drop[i] = true
				left++
				break
			}
		}
		if !drop[i] {
			kept = append(kept, i)
		}
	}
	for i, s := range found {
		if !drop[i] {
			dets = append(dets, s.Detection)
		}
	}
	return dets, left
}
