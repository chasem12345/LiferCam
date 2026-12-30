package hires

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"
	"sort"
	"sync"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/pick"
)

// Finder finds the birds in a picture and returns their boxes in the
// picture's own pixels.
type Finder interface {
	FindIn(ctx context.Context, img *image.RGBA) ([]core.Detection, error)
}

// Recording is one file of the better stream.
type Recording struct {
	Path string
	// Start is the time of the file's first frame as the watched stream tells
	// time. It need only be right to within Search: the rest is measured.
	Start time.Time
}

// Options are the settings of Files. Zero values mean the defaults.
type Options struct {
	// Finder looks for the bird again in the better picture, which gives a
	// tighter box and forgives a small error in time. Nil trusts the place the
	// watched stream gave.
	Finder Finder
	// MaxShotSide is the largest side of a picture in pixels (768).
	MaxShotSide int
	// RegionTimes is how many times the bird's longer side the square measures
	// that is taken from the large frame and shown to the finder (default
	// regionTimes).
	RegionTimes float64
	// Search is how far apart the two streams may run at most (2.5 s).
	Search time.Duration
	// MatchSeconds is how much of the watched stream is matched to measure
	// the gap (30).
	MatchSeconds float64
	// MinMatched is how many pictures must match, and MaxSpread how close the
	// middle half of their answers must lie, for a measured gap to be believed
	// (8, 0.15 s).
	MinMatched int
	MaxSpread  time.Duration
	// Threads is how many threads ffmpeg may use to take one frame (1).
	Threads int
	// FFmpeg and FFprobe are the program paths (default "ffmpeg", "ffprobe").
	FFmpeg, FFprobe string
	Log             *slog.Logger
}

func (o Options) fixed() Options {
	if o.MaxShotSide <= 0 {
		o.MaxShotSide = 768
	}
	if o.RegionTimes <= 0 {
		o.RegionTimes = regionTimes
	}
	if o.Search <= 0 {
		o.Search = 2500 * time.Millisecond
	}
	if o.MatchSeconds <= 0 {
		o.MatchSeconds = 30
	}
	if o.MinMatched <= 0 {
		o.MinMatched = 8
	}
	if o.MaxSpread <= 0 {
		o.MaxSpread = 150 * time.Millisecond
	}
	if o.Threads <= 0 {
		o.Threads = 1
	}
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.FFprobe == "" {
		o.FFprobe = "ffprobe"
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return o
}

// betterFPS is how many tiny pictures a second the better stream is decoded
// to when the gap is measured: the gap is known to about 1/betterFPS.
const betterFPS = 25

// regionTimes is how many times the bird's longer side the pulled region
// measures, and regionMin its smallest side in pixels. Four, because the
// finder misses a bird that fills its picture: on real footage 2.5 left more
// pictures unconfirmed and 6 was no better than 4.
const (
	regionTimes = 4
	regionMin   = 480
)

// refindIoU is how much a bird found in the better picture must overlap the
// place the watched stream gave to be taken for the same bird.
const refindIoU = 0.2

// insideMin is the finder score from which a bird found inside the expected
// box is taken in place of a weaker (or missing) overlapping detection.
const insideMin = 0.5

// confirmMin is the lowest finder score at which the large picture counts as
// showing a bird. A bare feeder that the small stream took for a bird scores
// under it in the large picture, when it is found there at all.
const confirmMin = 0.2

// piece is one recording and what is known about it.
type piece struct {
	Recording
	w, h    int
	seconds float64 // 0 when the file does not say

	known bool
	gap   float64 // better-file seconds minus watched seconds, once known
	// watch is the watched stream's tiny pictures that fall in this piece,
	// kept until the gap is known.
	watch []tiny
	// tried is how many moving pictures the last failed measurement had.
	tried int
}

// Stats counts what Files has done.
type Stats struct {
	Better  int64 // pictures taken from the better stream
	Refound int64 // of those, the bird was found again in the better picture
	Missed  int64 // pictures left as they were
	Gaps    int64 // recordings whose gap was measured
}

// Files takes pictures from recordings of the better stream: what a replay
// uses. It is safe for one goroutine calling Watch and another calling
// Improve.
type Files struct {
	o Options

	mu     sync.Mutex
	pieces []*piece
	tw, th int
	st     Stats
}

// NewFiles reads the size of every recording. The recordings are put in order
// of their start.
func NewFiles(ctx context.Context, recs []Recording, o Options) (*Files, error) {
	if len(recs) == 0 {
		return nil, errors.New("no recordings of the better stream were given")
	}
	f := &Files{o: o.fixed()}
	for _, r := range recs {
		w, h, s, err := size(ctx, f.o.FFprobe, r.Path)
		if err != nil {
			return nil, err
		}
		f.pieces = append(f.pieces, &piece{Recording: r, w: w, h: h, seconds: s})
	}
	sort.SliceStable(f.pieces, func(i, j int) bool { return f.pieces[i].Start.Before(f.pieces[j].Start) })
	return f, nil
}

// Stats returns the counters.
func (f *Files) Stats() Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

// pieceAt is the recording a watched time falls in: the last one that starts
// at or before it. The caller holds mu.
func (f *Files) pieceAt(t time.Time) *piece {
	i := sort.Search(len(f.pieces), func(i int) bool { return f.pieces[i].Start.After(t) })
	if i == 0 {
		return nil
	}
	return f.pieces[i-1]
}

// Watch is given every frame of the watched stream. It keeps a tiny grey copy
// of the frames of each recording until that recording's gap is known.
func (f *Files) Watch(fr *core.Frame) {
	if fr == nil || fr.W <= 0 || fr.H <= 0 {
		return
	}
	f.mu.Lock()
	p := f.pieceAt(fr.Time)
	if p == nil || p.known {
		f.mu.Unlock()
		return
	}
	if f.tw == 0 {
		f.tw, f.th = tinySize(fr.W, fr.H)
	}
	tw, th := f.tw, f.th
	f.mu.Unlock()
	// The shrinking is done outside the lock; only this goroutine adds.
	t := tiny{at: fr.Time.Sub(p.Start).Seconds(), px: shrink(fr.RGB, fr.W, fr.H, tw, th)}
	f.mu.Lock()
	if !p.known {
		p.watch = append(p.watch, t)
	}
	f.mu.Unlock()
}

// measure works out a recording's gap from the watched pictures up to `until`.
// Using only what was seen up to a given moment makes a replay give the same
// answer every time, however far ahead the frame reader has run.
func (f *Files) measure(ctx context.Context, p *piece, until time.Time) {
	limit := until.Sub(p.Start).Seconds()
	f.mu.Lock()
	if p.known {
		f.mu.Unlock()
		return
	}
	var watch []tiny
	for _, t := range p.watch {
		if t.at <= limit && t.at >= limit-f.o.MatchSeconds {
			watch = append(watch, t)
		}
	}
	tried, tw, th := p.tried, f.tw, f.th
	f.mu.Unlock()

	n := movedCount(watch)
	if n < f.o.MinMatched || n < 2*tried {
		return // too little to go on, or little more than last time
	}
	search := f.o.Search.Seconds()
	from := max(watch[0].at-search-0.5, 0)
	length := watch[len(watch)-1].at + search + 0.5 - from
	better, err := greys(ctx, f.o.FFmpeg, p.Path, from, length, betterFPS, tw, th)
	if err != nil {
		f.o.Log.Warn("the large stream could not be matched to the watched one", "file", p.Path, "error", err)
		f.mu.Lock()
		p.tried = n
		f.mu.Unlock()
		return
	}
	gap, matched, spread := gapOf(watch, timed(better, from, betterFPS), search)
	f.mu.Lock()
	defer f.mu.Unlock()
	if matched < f.o.MinMatched || spread > f.o.MaxSpread.Seconds() {
		p.tried = n
		f.o.Log.Info("the two streams could not be lined up yet", "file", p.Path, "matched", matched, "spread", fmt.Sprintf("%.2f", spread))
		return
	}
	p.known, p.gap, p.watch = true, gap, nil
	f.st.Gaps++
	f.o.Log.Info("the two streams are lined up", "file", p.Path, "gap", fmt.Sprintf("%+.2f s", gap), "matched", matched, "spread", fmt.Sprintf("%.2f", spread))
}

// even rounds down to an even number.
func even(v int) int { return v &^ 1 }

// region is the square of the better picture to pull for a bird at box (in
// the better picture's pixels): regionTimes the bird's longer side, at least
// regionMin, never more than the picture, placed around the bird and kept
// inside the picture. Its edges are even, as ffmpeg's cropping wants.
func region(box core.Box, w, h int, times float64) image.Rectangle {
	side := int(math.Ceil(max(box.W(), box.H()) * times))
	side = even(min(max(side, regionMin), min(w, h)))
	cx, cy := box.Centre()
	left := even(min(max(int(cx)-side/2, 0), w-side))
	top := even(min(max(int(cy)-side/2, 0), h-side))
	return image.Rect(left, top, left+side, top+side)
}

// Improve swaps each of a finished bird's pictures for one cut from the
// better stream at the same moment, and returns how many it swapped. A
// picture it cannot better (no recording covers the moment, the streams are
// not lined up yet, the frame cannot be read) is left as it was.
func (f *Files) Improve(ctx context.Context, tr *core.Track) int {
	if tr == nil {
		return 0
	}
	done := 0
	for i := range tr.Shots {
		if f.improve(ctx, &tr.Shots[i], tr.End) {
			done++
		}
	}
	f.mu.Lock()
	f.st.Better += int64(done)
	f.st.Missed += int64(len(tr.Shots) - done)
	f.mu.Unlock()
	return done
}

func (f *Files) improve(ctx context.Context, s *core.Shot, seenUntil time.Time) bool {
	if s.FrameW <= 0 || s.FrameH <= 0 {
		return false
	}
	f.mu.Lock()
	p := f.pieceAt(s.Time)
	known := p != nil && p.known
	f.mu.Unlock()
	if p == nil {
		return false
	}
	if !known {
		f.measure(ctx, p, seenUntil)
		f.mu.Lock()
		known = p.known
		f.mu.Unlock()
		if !known {
			return false
		}
	}
	at := s.Time.Sub(p.Start).Seconds() + p.gap
	if at < 0 || (p.seconds > 0 && at > p.seconds) {
		return false // the moment lies in the recording before or after
	}
	ok := f.o.take(ctx, p.Path, at, p.w, p.h, s)
	if ok && s.Second == core.SecondBird {
		f.mu.Lock()
		f.st.Refound++
		f.mu.Unlock()
	}
	return ok
}

// choose picks, among the birds found in the large picture, the one a
// sighting's picture is of. expected is where the small stream had the bird.
// It returns -1 when none fits.
//
// The bird is normally the detection that overlaps expected most (refindIoU
// or more). One case needs more: the small stream often draws a single box
// round a feeder and the bird on it, or round a bare feeder. The large picture
// then shows the feeder as a weak detection (or not at all) and the bird by
// itself well inside that box. So when the overlapping detection is weak or
// missing, a clear bird whose centre lies inside expected is taken instead.
func choose(dets []core.Detection, expected core.Box) int {
	chosen, best := -1, refindIoU
	for i, d := range dets {
		if v := core.IoU(d.Box, expected); v >= best {
			best, chosen = v, i
		}
	}
	if chosen >= 0 && dets[chosen].Score >= insideMin {
		return chosen
	}
	top := insideMin
	if chosen >= 0 {
		top = math.Max(top, dets[chosen].Score)
	}
	for i, d := range dets {
		cx, cy := d.Box.Centre()
		if i != chosen && d.Score >= top && cx >= expected[0] && cx <= expected[2] && cy >= expected[1] && cy <= expected[3] {
			top, chosen = d.Score, i
		}
	}
	return chosen
}

// take swaps one picture for the frame `at` seconds into the recording at
// path, whose pictures are w by h, and reports whether it did. With a finder
// it also notes on the picture whether the large frame shows a bird there
// (Shot.Second).
func (o Options) take(ctx context.Context, path string, at float64, w, h int, s *core.Shot) bool {
	sx, sy := float64(w)/float64(s.FrameW), float64(h)/float64(s.FrameH)
	want := core.Box{s.Box[0] * sx, s.Box[1] * sy, s.Box[2] * sx, s.Box[3] * sy}
	r := region(want, w, h, o.RegionTimes)
	img, err := pull(ctx, o.FFmpeg, path, at, r, o.Threads)
	if err != nil {
		if ctx.Err() == nil {
			o.Log.Warn("a picture could not be taken from the large stream", "file", path, "error", err)
		}
		return false
	}
	ox, oy := float64(r.Min.X), float64(r.Min.Y)
	in := core.Box{want[0] - ox, want[1] - oy, want[2] - ox, want[3] - oy}
	score, second := s.Score, core.SecondNone
	if o.Finder != nil {
		dets, err := o.Finder.FindIn(ctx, img)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				o.Log.Warn("the bird finder failed on a picture from the large stream", "error", err)
			}
		default:
			second = core.SecondNoBird
			if i := choose(dets, in); i >= 0 {
				in, score = dets[i].Box, dets[i].Score
				if score >= confirmMin {
					second = core.SecondBird
				}
			}
		}
	}
	crop := pick.CutImage(img, in, o.MaxShotSide)
	if crop == nil {
		return false
	}
	s.Crop, s.Score, s.Second = crop, score, second
	s.Box = core.Box{in[0] + ox, in[1] + oy, in[2] + ox, in[3] + oy}
	s.FrameW, s.FrameH = w, h
	s.Sharp = pick.Sharpness(crop)
	return true
}
