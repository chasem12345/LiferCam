// Package motion is a cheap "did anything move" check that runs on every
// frame's finder picture, so that the bird finder, which is expensive, only
// runs when there is something to look at. It works on a coarse grey grid and
// needs no video library.
package motion

import (
	"math"

	"lifercam/internal/core"
)

// cellSize is the side of a grid cell in finder-picture pixels.
const cellSize = 4

// noiseGrow is the share of itself a cell's noise level may move in a frame.
const noiseGrow = 0.02

// Options are the detector's settings. A zero field takes its default.
type Options struct {
	// Threshold is how far (0..255) a cell's grey must be from the background
	// to count as changed (default 12).
	Threshold float64
	// NoiseK and NoiseStep deal with places that never stop changing: lights
	// twinkling through leaves, a spinning reflector, a swaying branch. Every
	// cell keeps its own noise level, the middle value of how far it usually
	// is from the background, and has to differ by NoiseK times that level
	// to count (default 4; below zero turns this off). The level moves a
	// little each frame, by NoiseStep grey levels (default 0.05) or 2% of
	// itself, whichever is more, so a place has to be busy for more than
	// half of the time, for a good while, before it is held to a higher bar;
	// a bird that comes and goes does not get there.
	NoiseK    float64
	NoiseStep float64
	// MinCells is the fewest cells a region may have to be reported
	// (default 3). Single isolated changed cells are always thrown away
	// first, as sensor noise.
	MinCells int
	// MergeGap is the gap in cells under which two regions become one
	// (default 3): a bird's head and tail are one thing.
	MergeGap int
	// GlobalShare is the share of cells (0..1) that must change at once for
	// the change to be a light change or a shaken camera rather than a mover
	// (default 0.5).
	GlobalShare float64
	// BgRate is how much of each frame is mixed into the background (default
	// 0.02). A moving bird therefore leaves hardly a trace in it.
	BgRate float64
	// CatchUpFrames is how many frames in a row a cell may stay changed
	// before the background starts catching up fast (default 25, five
	// seconds at 5 frames a second); CatchUpRate is how fast (default 0.2).
	// That is what makes a moved feeder or a parked object stop counting.
	CatchUpFrames int
	CatchUpRate   float64
	// WarmupFrames is how many frames are used to learn the background
	// before any motion is reported (default 8).
	WarmupFrames int
	// SettleFrames is how many frames after a global change the background
	// follows the picture quickly (default 4).
	SettleFrames int
	// PadPx is added to every side of a region, in full-frame pixels
	// (default 16).
	PadPx float64
}

func (o *Options) fill() {
	if o.Threshold <= 0 {
		o.Threshold = 12
	}
	if o.NoiseK == 0 {
		o.NoiseK = 4
	}
	if o.NoiseStep <= 0 {
		o.NoiseStep = 0.05
	}
	if o.MinCells <= 0 {
		o.MinCells = 3
	}
	if o.MergeGap <= 0 {
		o.MergeGap = 3
	}
	if o.GlobalShare <= 0 {
		o.GlobalShare = 0.5
	}
	if o.BgRate <= 0 {
		o.BgRate = 0.02
	}
	if o.CatchUpFrames <= 0 {
		o.CatchUpFrames = 25
	}
	if o.CatchUpRate <= 0 {
		o.CatchUpRate = 0.2
	}
	if o.WarmupFrames <= 0 {
		o.WarmupFrames = 8
	}
	if o.SettleFrames <= 0 {
		o.SettleFrames = 4
	}
	if o.PadPx <= 0 {
		o.PadPx = 16
	}
}

// Result is what one picture showed.
type Result struct {
	// Moving is true when there is something to look at: at least one
	// region, or the first frame of a global change. Never true in warm-up.
	Moving bool
	// Fraction is the share of cells that differ from the background.
	Fraction float64
	// Global is true when a large share changed at once (a light change,
	// auto-exposure, camera shake, day/night switch). Regions is then empty.
	Global bool
	// Regions are the moving places, in full-frame pixels.
	Regions []core.Box
	// Warmup is true while the background is still being learnt.
	Warmup bool
	// Raised is the share of cells held to a higher bar than Threshold
	// because they are busy all the time.
	Raised float64
}

// Detector keeps the background for one camera. It is not safe for use from
// several goroutines.
type Detector struct {
	o Options

	// The frame geometry the state belongs to.
	fw, fh   int
	scale    float64
	ox, oy   float64 // where the finder picture's top left is in the frame
	vw, vh   int     // the covered part of the finder picture, pixels
	cols, rs int     // grid size

	cur     []float32
	bg      []float32
	dev     []float32 // each cell's noise level
	streak  []uint16
	changed []bool
	keep    []bool
	label   []int32
	acc     []uint32
	stack   []int32

	frames int // frames seen since the (re)start
	settle int // frames left of fast background following
	inGlob bool
}

// New makes a detector.
func New(o Options) *Detector {
	o.fill()
	return &Detector{o: o}
}

// reset sizes everything for a new frame geometry and starts learning again.
func (d *Detector) reset(v view) {
	d.fw, d.fh, d.scale = v.fw, v.fh, v.scale
	d.ox, d.oy, d.vw, d.vh = v.ox, v.oy, v.vw, v.vh
	d.cols = (d.vw + cellSize - 1) / cellSize
	d.rs = (d.vh + cellSize - 1) / cellSize
	n := d.cols * d.rs
	d.cur = make([]float32, n)
	d.bg = make([]float32, n)
	d.dev = make([]float32, n)
	d.streak = make([]uint16, n)
	d.changed = make([]bool, n)
	d.keep = make([]bool, n)
	d.label = make([]int32, n)
	d.acc = make([]uint32, d.cols)
	d.stack = d.stack[:0]
	d.frames = 0
	d.settle = 0
	d.inGlob = false
}

// grid averages the covered part of the finder picture (blue, green, red
// bytes) into grey cells.
func (d *Detector) grid(det []byte) {
	for cy := 0; cy < d.rs; cy++ {
		for i := range d.acc {
			d.acc[i] = 0
		}
		y0 := cy * cellSize
		y1 := min(y0+cellSize, d.vh)
		for y := y0; y < y1; y++ {
			row := det[y*core.DetSize*3 : y*core.DetSize*3+d.vw*3]
			for x := 0; x < d.vw; x++ {
				p := row[x*3 : x*3+3 : x*3+3]
				// Luma with integer weights; the byte order is B, G, R.
				d.acc[x/cellSize] += (uint32(p[0])*29 + uint32(p[1])*150 + uint32(p[2])*77) >> 8
			}
		}
		rows := y1 - y0
		for cx := 0; cx < d.cols; cx++ {
			w := min((cx+1)*cellSize, d.vw) - cx*cellSize
			d.cur[cy*d.cols+cx] = float32(d.acc[cx]) / float32(w*rows)
		}
	}
}

// view is how a finder picture maps onto the camera frame.
type view struct {
	fw, fh int
	scale  float64
	ox, oy float64
	vw, vh int
}

// Update looks at one finder picture that holds the whole frame. scale and the
// frame size say how the picture maps onto it (see core.Frame). A change of
// either makes the detector start over.
func (d *Detector) Update(det []byte, scale float64, frameW, frameH int) Result {
	return d.UpdateFrame(&core.Frame{Det: det, Scale: scale, W: frameW, H: frameH})
}

// UpdateFrame looks at a frame's finder picture, which may hold only a window
// of the frame. A change of the mapping makes the detector start over.
func (d *Detector) UpdateFrame(f *core.Frame) Result {
	return d.UpdateView(f.View(0), f.W, f.H)
}

// UpdateView looks at one of the finder pictures of a frame frameW by frameH. A
// camera with several windows has a Detector for each.
func (d *Detector) UpdateView(p core.View, frameW, frameH int) Result {
	det := p.Det
	if len(det) < core.DetSize*core.DetSize*3 || frameW <= 0 || frameH <= 0 || p.Scale <= 0 {
		return Result{}
	}
	v := view{fw: frameW, fh: frameH, scale: p.Scale, ox: p.OffX, oy: p.OffY}
	v.vw, v.vh = p.Covered(frameW, frameH)
	if d.cur == nil || v != (view{d.fw, d.fh, d.scale, d.ox, d.oy, d.vw, d.vh}) {
		d.reset(v)
	}
	d.grid(det)
	d.frames++
	n := len(d.cur)

	if d.frames <= d.o.WarmupFrames {
		// Running mean of the first frames: the first one seeds it.
		k := 1 / float32(d.frames)
		for i := range d.cur {
			d.bg[i] += (d.cur[i] - d.bg[i]) * k
		}
		return Result{Warmup: true}
	}

	thr := float32(d.o.Threshold)
	noiseK := float32(d.o.NoiseK)
	minStep := float32(d.o.NoiseStep)
	nChanged, nRaised := 0, 0
	for i := 0; i < n; i++ {
		diff := d.cur[i] - d.bg[i]
		if diff < 0 {
			diff = -diff
		}
		bar := thr
		if noiseK > 0 {
			if b := noiseK * d.dev[i]; b > bar {
				bar = b
				nRaised++
			}
			// Walk the cell's noise level towards the middle value of its
			// differences: a step up when this one is larger, a step down
			// when it is smaller. A cell that is quiet for more than half
			// of the time therefore stays near zero however large its
			// busy moments are. The step grows with the level, so a
			// strongly flickering place is learnt in about a minute and
			// forgotten as quickly.
			step := max(minStep, noiseGrow*d.dev[i])
			if diff > d.dev[i] {
				d.dev[i] += step
			} else if d.dev[i] > step {
				d.dev[i] -= step
			} else {
				d.dev[i] = 0
			}
		}
		c := diff > bar
		d.changed[i] = c
		if c {
			nChanged++
		}
	}
	res := Result{Fraction: float64(nChanged) / float64(n), Raised: float64(nRaised) / float64(n)}

	if res.Fraction >= d.o.GlobalShare {
		// Everything changed at once: not a mover. Take the picture as the
		// new background and follow it quickly for a moment in case the
		// exposure is still settling.
		copy(d.bg, d.cur)
		for i := range d.streak {
			d.streak[i] = 0
		}
		d.settle = d.o.SettleFrames
		res.Global = true
		res.Moving = !d.inGlob
		d.inGlob = true
		return res
	}
	d.inGlob = false

	// Background update. A cell changed for long enough is the new normal.
	rate := float32(d.o.BgRate)
	if d.settle > 0 {
		d.settle--
		rate = 0.5
	}
	catch := float32(d.o.CatchUpRate)
	for i := 0; i < n; i++ {
		r := rate
		if d.changed[i] {
			if d.settle == 0 {
				r = 0 // freeze: a passing bird must not leave a ghost in the background
			}
			if d.streak[i] < math.MaxUint16 {
				d.streak[i]++
			}
			if int(d.streak[i]) > d.o.CatchUpFrames && catch > r {
				r = catch
			}
		} else {
			d.streak[i] = 0
		}
		d.bg[i] += (d.cur[i] - d.bg[i]) * r
	}

	if d.settle > 0 {
		// Just after a global change the picture is not trusted.
		return res
	}
	res.Regions = d.regions()
	res.Moving = len(res.Regions) > 0
	return res
}

// cellBox is a rectangle of cells, inclusive at both ends.
type cellBox struct{ x0, y0, x1, y1, cells int }

// regions drops isolated cells, groups the rest into connected regions, merges
// regions that are close and turns them into full-frame boxes.
func (d *Detector) regions() []core.Box {
	cols, rows := d.cols, d.rs
	// Noise: a changed cell with no changed neighbour is thrown away.
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			i := y*cols + x
			d.keep[i] = false
			if !d.changed[i] {
				continue
			}
		nb:
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx, ny := x+dx, y+dy
					if nx >= 0 && nx < cols && ny >= 0 && ny < rows && d.changed[ny*cols+nx] {
						d.keep[i] = true
						break nb
					}
				}
			}
		}
	}
	for i := range d.label {
		d.label[i] = 0
	}
	var boxes []cellBox
	for start := range d.keep {
		if !d.keep[start] || d.label[start] != 0 {
			continue
		}
		id := int32(len(boxes) + 1)
		b := cellBox{x0: cols, y0: rows, x1: -1, y1: -1}
		d.stack = append(d.stack[:0], int32(start))
		d.label[start] = id
		for len(d.stack) > 0 {
			i := int(d.stack[len(d.stack)-1])
			d.stack = d.stack[:len(d.stack)-1]
			x, y := i%cols, i/cols
			b.cells++
			b.x0, b.x1 = min(b.x0, x), max(b.x1, x)
			b.y0, b.y1 = min(b.y0, y), max(b.y1, y)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || nx >= cols || ny < 0 || ny >= rows {
						continue
					}
					j := ny*cols + nx
					if d.keep[j] && d.label[j] == 0 {
						d.label[j] = id
						d.stack = append(d.stack, int32(j))
					}
				}
			}
		}
		boxes = append(boxes, b)
	}
	boxes = mergeClose(boxes, d.o.MergeGap)
	var out []core.Box
	for _, b := range boxes {
		if b.cells < d.o.MinCells {
			continue
		}
		out = append(out, d.toFrame(b))
	}
	return out
}

// mergeClose joins boxes that are within gap cells of each other, until no
// two are.
func mergeClose(bs []cellBox, gap int) []cellBox {
	for again := true; again; {
		again = false
	outer:
		for i := 0; i < len(bs); i++ {
			for j := i + 1; j < len(bs); j++ {
				a, b := bs[i], bs[j]
				if a.x0-gap <= b.x1 && b.x0-gap <= a.x1 && a.y0-gap <= b.y1 && b.y0-gap <= a.y1 {
					bs[i] = cellBox{min(a.x0, b.x0), min(a.y0, b.y0), max(a.x1, b.x1), max(a.y1, b.y1), a.cells + b.cells}
					bs = append(bs[:j], bs[j+1:]...)
					again = true
					break outer
				}
			}
		}
	}
	return bs
}

// toFrame converts a rectangle of cells to full-frame pixels, with padding,
// clipped to the frame.
func (d *Detector) toFrame(b cellBox) core.Box {
	x0 := float64(b.x0*cellSize)/d.scale + d.ox
	y0 := float64(b.y0*cellSize)/d.scale + d.oy
	x1 := float64(min((b.x1+1)*cellSize, d.vw))/d.scale + d.ox
	y1 := float64(min((b.y1+1)*cellSize, d.vh))/d.scale + d.oy
	p := d.o.PadPx
	return core.Box{
		math.Max(x0-p, 0), math.Max(y0-p, 0),
		math.Min(x1+p, float64(d.fw)), math.Min(y1+p, float64(d.fh)),
	}
}
