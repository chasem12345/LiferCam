// Command lcfinders runs two bird finders over the same recordings and says
// how the second compares with the first: how long each takes on a frame, and
// how many of the first one's birds the second one also finds.
//
//	lcfinders -a yolox_s.onnx -asize 640 -b yolox_tiny.onnx -bsize 416 [-fps 5] [-threads N] a.mkv ...
//	lcfinders -a yolox_s.onnx -b yolox_s_anysize.onnx -bsize 640x384 a.mkv ...
//
// Both must be YOLOX models with the usual answer (one row of 85 values per
// grid cell, strides 8, 16 and 32) and an input of the size given: one number
// for a square, or width x height. The frame is shrunk to fit and put at the
// top left, the rest is grey. It is the measuring tool for choosing a cheaper
// finder: the first model is the yardstick, not the truth.
//
// Without -b it only times the one finder, and says what processor time a frame
// takes and how much memory the program holds with it. -asize may then be a
// list ("640x384,640"): the one copy of the network is run at each size in
// turn, as a camera and a look at the large stream share it.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lifercam/internal/ort"
)

const (
	values    = 85
	birdClass = 14
	padValue  = 114
	nmsIoU    = 0.45
)

type box struct{ x0, y0, x1, y1, score float64 }

func (b box) area() float64 { return math.Max(0, b.x1-b.x0) * math.Max(0, b.y1-b.y0) }

func iou(a, b box) float64 {
	inter := math.Max(0, math.Min(a.x1, b.x1)-math.Max(a.x0, b.x0)) * math.Max(0, math.Min(a.y1, b.y1)-math.Max(a.y0, b.y0))
	return inter / (a.area() + b.area() - inter + 1e-9)
}

// canvas is the size of the picture a finder is given.
type canvas struct{ w, h int }

func (c canvas) String() string { return fmt.Sprintf("%dx%d", c.w, c.h) }

// parseCanvas reads "640" or "640x384".
func parseCanvas(s string) (canvas, error) {
	ws, hs, two := strings.Cut(s, "x")
	if !two {
		hs = ws
	}
	w, errW := strconv.Atoi(ws)
	h, errH := strconv.Atoi(hs)
	if errW != nil || errH != nil || w < 32 || h < 32 || w%32 != 0 || h%32 != 0 {
		return canvas{}, fmt.Errorf("%q is not a finder size: give 640 or 640x384, each a multiple of 32", s)
	}
	return canvas{w, h}, nil
}

// decode turns a YOLOX answer for an input of the size c into bird boxes in the
// recording's own pixels (r = finder pixel / recording pixel), best first,
// overlaps removed. Boxes under min are dropped.
func decode(out []float32, c canvas, r, min float64) ([]box, error) {
	cells := 0
	for _, s := range []int{8, 16, 32} {
		cells += (c.w / s) * (c.h / s)
	}
	if len(out) != cells*values {
		return nil, fmt.Errorf("the finder gave %d values, a %s pixel YOLOX gives %d", len(out), c, cells*values)
	}
	var all []box
	k := 0
	for _, s := range []int{8, 16, 32} {
		st := float64(s)
		for gy := 0; gy < c.h/s; gy++ {
			for gx := 0; gx < c.w/s; gx++ {
				o := out[k*values : (k+1)*values]
				k++
				score := float64(o[4]) * float64(o[5+birdClass])
				if !(score >= min) {
					continue
				}
				cx, cy := (float64(o[0])+float64(gx))*st, (float64(o[1])+float64(gy))*st
				w, h := math.Exp(float64(o[2]))*st, math.Exp(float64(o[3]))*st
				all = append(all, box{(cx - w/2) / r, (cy - h/2) / r, (cx + w/2) / r, (cy + h/2) / r, score})
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	var keep []box
	for _, b := range all {
		ok := true
		for _, k := range keep {
			if iou(b, k) > nmsIoU {
				ok = false
				break
			}
		}
		if ok {
			keep = append(keep, b)
		}
	}
	return keep, nil
}

// probe returns a recording's picture size.
func probe(ctx context.Context, path string) (w, h int, err error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "csv=p=0:s=x", path).Output()
	if err != nil {
		return 0, 0, fmt.Errorf("ffprobe could not read %s", path)
	}
	if _, err := fmt.Sscanf(string(out), "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("ffprobe gave no picture size for %s", path)
	}
	return w, h, nil
}

type result struct {
	frames [][]box
	ms     []float64 // model time per frame
	height int       // the recording's picture height
}

// scan runs one finder over one recording at fps frames a second.
func scan(ctx context.Context, s *ort.Session, c canvas, path string, fps, min float64) (*result, error) {
	w, h, err := probe(ctx, path)
	if err != nil {
		return nil, err
	}
	r := math.Min(float64(c.w)/float64(w), float64(c.h)/float64(h))
	dw, dh := int(math.Round(float64(w)*r)), int(math.Round(float64(h)*r))
	pad := fmt.Sprintf("0x%02x%02x%02x", padValue, padValue, padValue)
	vf := fmt.Sprintf("fps=%s,scale=%d:%d:flags=area,format=bgr24,pad=%d:%d:0:0:color=%s",
		strconv.FormatFloat(fps, 'f', -1, 64), dw, dh, c.w, c.h, pad)
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-i", path, "-an", "-vf", vf,
		"-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "bgr24", "pipe:1")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg did not start: %w", err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	rd := bufio.NewReaderSize(pipe, 1<<20)
	plane := c.w * c.h
	raw := make([]byte, plane*3)
	in := make([]float32, plane*3)
	var out []float32
	res := &result{height: h}
	for {
		if _, err := io.ReadFull(rd, raw); err != nil {
			break
		}
		for i := 0; i < plane; i++ {
			in[i] = float32(raw[i*3])
			in[plane+i] = float32(raw[i*3+1])
			in[2*plane+i] = float32(raw[i*3+2])
		}
		t0 := time.Now()
		o, _, err := s.Run(ctx, in, []int64{1, 3, int64(c.h), int64(c.w)}, out)
		if err != nil {
			return nil, err
		}
		out = o
		res.ms = append(res.ms, float64(time.Since(t0).Microseconds())/1000)
		boxes, err := decode(out, c, r, min)
		if err != nil {
			return nil, err
		}
		res.frames = append(res.frames, boxes)
	}
	if len(res.frames) == 0 {
		return nil, fmt.Errorf("no frames came out of %s", path)
	}
	return res, nil
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// tally is how one finder's birds fare against the other's.
type tally struct {
	birds, also int // birds of the yardstick at this bar; how many the other also has
}

// compare counts, for every bird a finds at bar or more, whether b has a box
// at the same place (IoU 0.3 or more) scoring at least low.
func compare(a, b [][]box, bar, low float64) (t tally, frames, framesAlso int) {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		any, anyB := false, false
		for _, x := range a[i] {
			if x.score < bar {
				continue
			}
			any = true
			t.birds++
			for _, y := range b[i] {
				if y.score >= low && iou(x, y) >= 0.3 {
					t.also++
					break
				}
			}
		}
		for _, y := range b[i] {
			if y.score >= low {
				anyB = true
				break
			}
		}
		if any {
			frames++
			if anyB {
				framesAlso++
			}
		}
	}
	return t, frames, framesAlso
}

// differences is how the second finder's boxes lie against the first one's,
// over the birds both have.
type differences struct {
	n, under99, under95, under90 int
	sumIoU, worstIoU             float64
	higher                       float64   // the sum of B's score less A's
	centre, size, score          []float64 // recording pixels, recording pixels, score
	onlyA, onlyB                 []float64 // scores of the birds the other does not have
}

// overlaps is where in boxes the box scoring at least low lies that covers x
// best, with an overlap of 0.3 or more, and -1 when there is none. Boxes marked
// in used are passed over.
func overlaps(x box, boxes []box, low float64, used []bool) (int, float64) {
	at, best := -1, 0.3
	for i, y := range boxes {
		if v := iou(x, y); y.score >= low && (used == nil || !used[i]) && v >= best {
			at, best = i, v
		}
	}
	return at, best
}

// match pairs the birds of two finders one to one, best first, and adds them to
// d. A bird of the first scoring bar or more is paired with a box of the second
// scoring low or more. keep says which birds are counted.
func (d *differences) match(a, b []box, bar, low float64, keep func(box) bool) {
	used := make([]bool, len(b))
	for _, x := range a {
		if x.score < bar {
			continue
		}
		at, best := overlaps(x, b, low, used)
		if at < 0 {
			if keep(x) {
				d.onlyA = append(d.onlyA, x.score)
			}
			continue
		}
		used[at] = true
		if !keep(x) {
			continue
		}
		y := b[at]
		if d.n == 0 || best < d.worstIoU {
			d.worstIoU = best
		}
		d.n++
		d.sumIoU += best
		d.higher += y.score - x.score
		if best < 0.99 {
			d.under99++
		}
		if best < 0.95 {
			d.under95++
		}
		if best < 0.90 {
			d.under90++
		}
		d.centre = append(d.centre, math.Hypot((x.x0+x.x1-y.x0-y.x1)/2, (x.y0+x.y1-y.y0-y.y1)/2))
		d.size = append(d.size, math.Max(math.Abs((x.x1-x.x0)-(y.x1-y.x0)), math.Abs((x.y1-x.y0)-(y.y1-y.y0))))
		d.score = append(d.score, math.Abs(x.score-y.score))
	}
	// A bird of the second finder is its own when the first has no box of low
	// or more there.
	for _, y := range b {
		if y.score < bar || !keep(y) {
			continue
		}
		if at, _ := overlaps(y, a, low, nil); at < 0 {
			d.onlyB = append(d.onlyB, y.score)
		}
	}
}

// spread is the middle value, the value 99 in 100 stay under, and the largest.
func spread(v []float64) string {
	if len(v) == 0 {
		return "-"
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return fmt.Sprintf("median %.3f, 99%% under %.3f, largest %.3f", s[len(s)/2], s[len(s)*99/100], s[len(s)-1])
}

func (d *differences) print(what string) {
	fmt.Printf("\n%s: %d birds in both, %d only A, %d only B\n", what, d.n, len(d.onlyA), len(d.onlyB))
	if d.n > 0 {
		fmt.Printf("  overlap: mean %.4f, smallest %.3f; under 0.99: %d, under 0.95: %d, under 0.90: %d\n", d.sumIoU/float64(d.n), d.worstIoU, d.under99, d.under95, d.under90)
		fmt.Printf("  centre moved, pixels:  %s\n", spread(d.centre))
		fmt.Printf("  width or height, pixels: %s\n", spread(d.size))
		fmt.Printf("  score:                 %s; B less A on average %+.4f\n", spread(d.score), d.higher/float64(d.n))
	}
	if len(d.onlyA) > 0 {
		fmt.Printf("  scores of birds only A has: %s\n", spread(d.onlyA))
	}
	if len(d.onlyB) > 0 {
		fmt.Printf("  scores of birds only B has: %s\n", spread(d.onlyB))
	}
}

// processorTime is the processor time this program has used itself (not
// ffmpeg's).
func processorTime() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// held is the memory the program holds now, in MB, 0 when it cannot be read.
func held() int {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	_, after, ok := strings.Cut(string(raw), "VmRSS:")
	if !ok {
		return 0
	}
	var kb int
	fmt.Sscanf(after, "%d", &kb) //nolint:errcheck // 0 stands for unknown
	return kb / 1024
}

// timeOne runs one finder on a picture of noise many times, at each size in
// turn, and says what a run costs. The picture's content does not change the
// work a run takes.
func timeOne(ctx context.Context, path string, sizes []canvas, threads, runs int) error {
	ins := make([][]float32, len(sizes))
	seed := uint32(12345)
	for j, c := range sizes {
		ins[j] = make([]float32, 3*c.w*c.h)
		for i := range ins[j] {
			seed = seed*1664525 + 1013904223
			ins[j][i] = float32(seed >> 24)
		}
	}
	before := held()
	s, err := ort.NewSession(path, ort.Options{Threads: threads, NoSpin: true})
	if err != nil {
		return err
	}
	defer s.Close()
	outs := make([][]float32, len(sizes))
	one := func(j int) (err error) {
		outs[j], _, err = s.Run(ctx, ins[j], []int64{1, 3, int64(sizes[j].h), int64(sizes[j].w)}, outs[j])
		return err
	}
	for i := range 5 * len(sizes) {
		if err := one(i % len(sizes)); err != nil {
			return err
		}
	}
	ms := make([][]float64, len(sizes))
	cpu := processorTime()
	for range runs {
		for j := range sizes {
			t := time.Now()
			if err := one(j); err != nil {
				return err
			}
			ms[j] = append(ms[j], float64(time.Since(t).Microseconds())/1000)
		}
	}
	cpu = processorTime() - cpu
	mem := held() - before
	for j, c := range sizes {
		fmt.Printf("%s, %d thread(s), %d runs: %.1f ms a run (median)\n", c, threads, runs, median(ms[j]))
	}
	fmt.Printf("  %.1f ms of processor time a run, session holds %d MB\n", float64(cpu.Microseconds())/1000/float64(runs*len(sizes)), mem)
	return nil
}

func pct(a, b int) string {
	if b == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(a)/float64(b))
}

func main() {
	aPath := flag.String("a", "", "the yardstick finder (an ONNX file)")
	aSize := flag.String("asize", "640", "its input size: 640 or widthxheight")
	bPath := flag.String("b", "", "the finder to compare")
	bSize := flag.String("bsize", "416", "its input size")
	fps := flag.Float64("fps", 5, "frames a second to look at")
	threads := flag.Int("threads", 6, "threads a model run may use")
	low := flag.Float64("min", 0.10, "the lowest score that counts as a bird (the program's own bar is 0.10)")
	edge := flag.Float64("edge", 16, "a bird whose box ends this close to the bottom of the frame is also counted apart, in recording pixels")
	runs := flag.Int("runs", 100, "timed runs when only -a is given")
	flag.Parse()
	var sizes []canvas
	var errA error
	for _, one := range strings.Split(*aSize, ",") {
		c, err := parseCanvas(one)
		errA = errors.Join(errA, err)
		sizes = append(sizes, c)
	}
	b, errB := parseCanvas(*bSize)
	if err := errors.Join(errA, errB); err != nil {
		fmt.Fprintln(os.Stderr, "lcfinders:", err)
		os.Exit(2)
	}
	var err error
	switch {
	case *aPath != "" && *bPath == "" && flag.NArg() == 0 && *runs > 0:
		err = timeOne(context.Background(), *aPath, sizes, *threads, *runs)
	case *aPath != "" && *bPath != "" && flag.NArg() > 0 && len(sizes) == 1:
		err = run(context.Background(), *aPath, sizes[0], *bPath, b, *fps, *threads, *low, *edge, flag.Args())
	default:
		fmt.Fprintln(os.Stderr, "usage: lcfinders -a A.onnx -asize 640 -b B.onnx -bsize 640x384 [-fps 5] [-threads N] recording ...\n       lcfinders -a A.onnx -asize 640x384 [-threads N] [-runs 100]")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "lcfinders:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, aPath string, aSize canvas, bPath string, bSize canvas, fps float64, threads int, low, edge float64, files []string) error {
	opt := ort.Options{Threads: threads, NoSpin: true}
	a, err := ort.NewSession(aPath, opt)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := ort.NewSession(bPath, opt)
	if err != nil {
		return err
	}
	defer b.Close()

	var af, bf [][]box
	var ams, bms []float64
	bars := []float64{0.10, 0.30, 0.50}
	all, bottom, rest := make([]differences, len(bars)), make([]differences, len(bars)), make([]differences, len(bars))
	for _, f := range files {
		ra, err := scan(ctx, a, aSize, f, fps, 0.01)
		if err != nil {
			return err
		}
		rb, err := scan(ctx, b, bSize, f, fps, 0.01)
		if err != nil {
			return err
		}
		n := min(len(ra.frames), len(rb.frames))
		if len(ra.frames) != len(rb.frames) {
			fmt.Printf("%s: A read %d frames and B %d\n", f, len(ra.frames), len(rb.frames))
		}
		af, bf = append(af, ra.frames[:n]...), append(bf, rb.frames[:n]...)
		ams, bms = append(ams, ra.ms...), append(bms, rb.ms...)
		atEdge := func(x box) bool { return x.y1 >= float64(ra.height)-edge }
		for i := range n {
			for j, bar := range bars {
				all[j].match(ra.frames[i], rb.frames[i], bar, low, func(box) bool { return true })
				bottom[j].match(ra.frames[i], rb.frames[i], bar, low, atEdge)
				rest[j].match(ra.frames[i], rb.frames[i], bar, low, func(x box) bool { return !atEdge(x) })
			}
		}
	}
	fmt.Printf("%d frames from %d recording(s), %d thread(s)\n", len(af), len(files), threads)
	fmt.Printf("A (%s): %.1f ms a frame (median)\nB (%s): %.1f ms a frame (median)\n", aSize, median(ams), bSize, median(bms))
	fmt.Printf("\n%-34s %8s %10s %10s\n", "A's birds scoring at least", "birds", "B has it", "share")
	for _, bar := range []float64{0.10, 0.30, 0.50, 0.70} {
		t, fr, frAlso := compare(af, bf, bar, low)
		fmt.Printf("%-34.2f %8d %10d %10s   frames with a bird: %d, B agrees on %s\n", bar, t.birds, t.also, pct(t.also, t.birds), fr, pct(frAlso, fr))
	}
	fmt.Printf("\n%-34s %8s %10s %10s\n", "B's birds scoring at least", "birds", "A has it", "share")
	for _, bar := range []float64{0.10, 0.30, 0.50, 0.70} {
		t, _, _ := compare(bf, af, bar, low)
		fmt.Printf("%-34.2f %8d %10d %10s\n", bar, t.birds, t.also, pct(t.also, t.birds))
	}
	for j, bar := range bars {
		all[j].print(fmt.Sprintf("Birds scoring %.2f or more", bar))
		bottom[j].print(fmt.Sprintf("Of those, ending within %.0f pixels of the bottom", edge))
		rest[j].print("Of those, the others")
	}
	return nil
}
