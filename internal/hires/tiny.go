// Package hires takes a bird's pictures from a better copy of the same
// moments. A camera sends two streams: a small one that is cheap to decode
// and a large one that is costly. The small one is watched all the time to
// find and follow the birds; the large one is only kept on disk, undecoded,
// and a single frame is pulled out of it for each picture a finished bird
// keeps.
//
// The two streams do not share a clock, so the first job is to learn how far
// apart they run. That is measured from the pictures themselves: tiny grey
// copies of the small stream's frames are matched to tiny grey copies of the
// large stream's frames, and the middle of the differences is the gap. On one
// camera's own two streams the gap holds to a few hundredths of a second for
// as long as the recording runs.
package hires

import (
	"math"
	"sort"
)

// tinyW is the width of the grey pictures the two streams are matched by.
const tinyW = 96

// moved is how much the average grey level of a tiny picture must differ from
// the one before it for the picture to be worth matching. When nothing moved
// every frame of the other stream matches equally well.
const moved = 0.6

// tiny is one small grey picture of the watched stream.
type tiny struct {
	at float64 // seconds into the recording, by the watched stream's clock
	px []byte
}

// tinySize is the size of the tiny picture for a frame of w by h.
func tinySize(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return tinyW, tinyW * 9 / 16
	}
	return tinyW, max(2, int(math.Round(float64(tinyW)*float64(h)/float64(w))))
}

// shrink turns an RGB picture (3 bytes a pixel) into a tw by th grey one, each
// grey pixel the average of the block of the picture it covers.
func shrink(rgb []byte, w, h, tw, th int) []byte {
	out := make([]byte, tw*th)
	if w <= 0 || h <= 0 || len(rgb) < w*h*3 {
		return out
	}
	for ty := 0; ty < th; ty++ {
		y0, y1 := ty*h/th, max((ty+1)*h/th, ty*h/th+1)
		for tx := 0; tx < tw; tx++ {
			x0, x1 := tx*w/tw, max((tx+1)*w/tw, tx*w/tw+1)
			sum, n := 0, 0
			for y := y0; y < y1 && y < h; y++ {
				row := rgb[(y*w+x0)*3 : (y*w+min(x1, w))*3]
				for i := 0; i+2 < len(row); i += 3 {
					sum += 77*int(row[i]) + 150*int(row[i+1]) + 29*int(row[i+2])
					n++
				}
			}
			if n > 0 {
				out[ty*tw+tx] = byte(sum / n >> 8)
			}
		}
	}
	return out
}

func mean(p []byte) float64 {
	s := 0
	for _, v := range p {
		s += int(v)
	}
	if len(p) == 0 {
		return 0
	}
	return float64(s) / float64(len(p))
}

// differ is how unlike two tiny pictures are: the average difference of their
// grey levels once each picture's own average is taken away, so one stream
// being a little brighter than the other does not count.
func differ(a, b []byte, ma, mb float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return math.Inf(1)
	}
	shift := int(math.Round((ma - mb) * 16))
	s := 0
	for i := range a {
		d := (int(a[i])-int(b[i]))*16 - shift
		if d < 0 {
			d = -d
		}
		s += d
	}
	return float64(s) / float64(16*len(a))
}

// movedCount is how many of the pictures differ enough from the one before.
func movedCount(watch []tiny) int {
	n := 0
	for i := 1; i < len(watch); i++ {
		if differ(watch[i].px, watch[i-1].px, 0, 0) >= moved {
			n++
		}
	}
	return n
}

// gapOf matches each watched picture in which something moved to the better
// stream's picture most like it, looking `search` seconds either side. better
// must be in order of time. It returns the middle of (better time - watched
// time), how many pictures were matched, and how far apart the middle half of
// the answers lie (small when the match is sure).
func gapOf(watch, better []tiny, search float64) (gap float64, matched int, spread float64) {
	if len(watch) < 2 || len(better) == 0 {
		return 0, 0, 0
	}
	means := make([]float64, len(better))
	for j, b := range better {
		means[j] = mean(b.px)
	}
	// slack is how much of the search window may be missing at either end: a
	// picture whose window is cut off would be matched to the wrong end of it.
	const slack = 0.1
	first, last := better[0].at, better[len(better)-1].at
	var gaps []float64
	for i := 1; i < len(watch); i++ {
		w := watch[i]
		if differ(w.px, watch[i-1].px, 0, 0) < moved {
			continue
		}
		if first > w.at-search+slack || last < w.at+search-slack {
			continue
		}
		lo := sort.Search(len(better), func(j int) bool { return better[j].at >= w.at-search })
		mw := mean(w.px)
		best, at := math.Inf(1), -1
		for j := lo; j < len(better) && better[j].at <= w.at+search; j++ {
			if d := differ(w.px, better[j].px, mw, means[j]); d < best {
				best, at = d, j
			}
		}
		if at >= 0 {
			gaps = append(gaps, better[at].at-w.at)
		}
	}
	if len(gaps) == 0 {
		return 0, 0, 0
	}
	sort.Float64s(gaps)
	q := func(p float64) float64 { return gaps[min(len(gaps)-1, int(p*float64(len(gaps))))] }
	return q(0.5), len(gaps), q(0.75) - q(0.25)
}

// timed gives pictures decoded at fps a second, the first at `from` seconds,
// their times.
func timed(px [][]byte, from, fps float64) []tiny {
	out := make([]tiny, len(px))
	for j, p := range px {
		out[j] = tiny{at: from + float64(j)/fps, px: p}
	}
	return out
}
