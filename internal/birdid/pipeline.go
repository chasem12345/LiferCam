// Package birdid finds the bird in a picture and names it, with the same two
// models and the same arithmetic as LiferList's server, as ported to LiferCull and from there to LiferCam:
// YOLOX-S to find the bird, BioCLIP 2 (vision tower, int8) to describe the
// crop, and a zero-shot match of that description against one text row per
// species.
//
// This file is the arithmetic, with no model or file access: it is a port of
// LiferList's pipeline.ts and must stay in step with it, because the text
// matrix and the published thresholds were tuned against exactly these steps.
package birdid

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sort"

	"golang.org/x/image/draw"

	"lifercam/internal/core"
)

const (
	YoloxSize    = 640
	padValue     = 114
	birdClass    = 14 // "bird" in the COCO class list
	detMinScore  = 0.01
	nmsIoU       = 0.45
	cropPad      = 0.125
	BioSize      = 224
	yoloxAnchors = 8400
	yoloxValues  = 85

	// BoxMin is the lowest detector score at which a box counts as a bird.
	BoxMin = 0.10
)

var (
	clipMean     = [3]float64{0.48145466, 0.4578275, 0.40821073}
	clipStd      = [3]float64{0.26862954, 0.26130258, 0.27577711}
	yoloxStrides = [3]int{8, 16, 32}
)

// Box, Detection and Candidate are the project's shared types (package core),
// so the stages of LiferCam hand them to each other without a conversion.
type (
	Box       = core.Box
	Detection = core.Detection
	Candidate = core.Candidate
)

// StoredMax is how many candidates TopK keeps, as LiferList stores them.
const StoredMax = 50

// LetterboxGeometry returns the scale and size a photo is resized to before
// it is pasted on the detector's 640x640 canvas.
func LetterboxGeometry(width, height int) (r float64, w, h int) {
	r = math.Min(YoloxSize/float64(height), YoloxSize/float64(width))
	return r, max(1, int(float64(width)*r)), max(1, int(float64(height)*r))
}

// Letterbox resizes src (smooth, two-tap) and returns the detector input:
// 1x3x640x640, blue-green-red planes, values 0..255, grey 114 padding at the
// right and bottom.
func Letterbox(src *image.RGBA, out []float32) ([]float32, float64) {
	b := src.Bounds()
	r, w, h := LetterboxGeometry(b.Dx(), b.Dy())
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(small, small.Bounds(), src, b, draw.Src, nil)
	const plane = YoloxSize * YoloxSize
	if cap(out) < 3*plane {
		out = make([]float32, 3*plane)
	}
	out = out[:3*plane]
	for i := range out {
		out[i] = padValue
	}
	for y := 0; y < h; y++ {
		row := small.Pix[y*small.Stride:]
		for x := 0; x < w; x++ {
			d := y*YoloxSize + x
			out[d] = float32(row[x*4+2])
			out[plane+d] = float32(row[x*4+1])
			out[2*plane+d] = float32(row[x*4])
		}
	}
	return out, r
}

// nms keeps the best-scoring boxes that do not overlap a kept box by more
// than the IoU limit. It returns indexes into boxes, best first.
func nms(boxes []Box, scores []float64) []int {
	order := make([]int, len(scores))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	var keep []int
	for len(order) > 0 {
		i := order[0]
		keep = append(keep, i)
		a := boxes[i]
		areaA := (a[2] - a[0]) * (a[3] - a[1])
		rest := order[:0:0]
		for _, j := range order[1:] {
			b := boxes[j]
			inter := math.Max(0, math.Min(a[2], b[2])-math.Max(a[0], b[0])) * math.Max(0, math.Min(a[3], b[3])-math.Max(a[1], b[1]))
			areaB := (b[2] - b[0]) * (b[3] - b[1])
			if inter/(areaA+areaB-inter+1e-9) <= nmsIoU {
				rest = append(rest, j)
			}
		}
		order = rest
	}
	return keep
}

// DecodeYOLOX turns the detector output (8400 rows of 85 values) into bird
// boxes in photo pixels, best first, after overlap removal.
func DecodeYOLOX(out []float32, r float64) ([]Detection, error) {
	if len(out) != yoloxAnchors*yoloxValues {
		return nil, fmt.Errorf("birdid: detector gave %d values, expected %d", len(out), yoloxAnchors*yoloxValues)
	}
	var boxes []Box
	var scores []float64
	k := 0
	for _, s := range yoloxStrides {
		n := YoloxSize / s
		for gy := 0; gy < n; gy++ {
			for gx := 0; gx < n; gx++ {
				o := out[k*yoloxValues : (k+1)*yoloxValues]
				k++
				score := float64(o[4]) * float64(o[5+birdClass])
				if !(score >= detMinScore) {
					continue
				}
				st := float64(s)
				cx, cy := (float64(o[0])+float64(gx))*st, (float64(o[1])+float64(gy))*st
				w, h := math.Exp(float64(o[2]))*st, math.Exp(float64(o[3]))*st
				boxes = append(boxes, Box{(cx - w/2) / r, (cy - h/2) / r, (cx + w/2) / r, (cy + h/2) / r})
				scores = append(scores, score)
			}
		}
	}
	keep := nms(boxes, scores)
	dets := make([]Detection, len(keep))
	for i, j := range keep {
		dets[i] = Detection{Score: scores[j], Box: boxes[j]}
	}
	return dets, nil
}

// RoundHalfEven rounds to the nearest integer, halves to the even one, as
// Python's round() does (LiferList's roundHalfEven). Math.round-style half-up
// would move every .5 of an even integer and change the crop by a pixel.
func RoundHalfEven(x float64) float64 {
	f := math.Floor(x)
	d := x - f
	switch {
	case d < 0.5:
		return f
	case d > 0.5:
		return f + 1
	case math.Mod(f, 2) == 0:
		return f
	}
	return f + 1
}

// SquareCropRect is the square around a box that goes to the classifier: the
// box's longer side plus 12.5% on each side, kept inside the photo where it
// fits. The rectangle may reach outside a photo narrower than the square.
func SquareCropRect(box Box, width, height int) image.Rectangle {
	w, h := float64(width), float64(height)
	cx, cy := (box[0]+box[2])/2, (box[1]+box[3])/2
	side := math.Min(math.Max(box[2]-box[0], box[3]-box[1])*(1+2*cropPad), math.Max(w, h))
	left := (w - side) / 2
	if side <= w {
		left = math.Min(math.Max(cx-side/2, 0), w-side)
	}
	top := (h - side) / 2
	if side <= h {
		top = math.Min(math.Max(cy-side/2, 0), h-side)
	}
	return image.Rect(int(RoundHalfEven(left)), int(RoundHalfEven(top)), int(RoundHalfEven(left+side)), int(RoundHalfEven(top+side)))
}

// CutSquare cuts rect out of src at the picture's own resolution, black where
// rect is outside the picture. It is the first half of Crop224, kept apart so
// a caller can cut a crop once and hand it to NameCrops.
func CutSquare(src *image.RGBA, rect image.Rectangle) *image.RGBA {
	w, h := max(1, rect.Dx()), max(1, rect.Dy())
	crop := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(crop.Pix); i += 4 {
		crop.Pix[i] = 255
	}
	sb := src.Bounds()
	draw.Draw(crop, sb.Sub(sb.Min).Sub(rect.Min).Intersect(crop.Bounds()), src, sb.Min.Add(image.Pt(max(rect.Min.X, 0), max(rect.Min.Y, 0))), draw.Src)
	return crop
}

// Crop224 cuts rect out of src (black where rect is outside the photo) and
// resizes it to 224x224 with a cubic (Catmull-Rom) filter.
func Crop224(src *image.RGBA, rect image.Rectangle) *image.RGBA {
	return Resize224(CutSquare(src, rect))
}

// BioTensor returns the classifier input for a 224x224 crop: 1x3x224x224,
// red-green-blue planes, CLIP mean and deviation.
func BioTensor(crop *image.RGBA, out []float32) []float32 {
	const plane = BioSize * BioSize
	if cap(out) < 3*plane {
		out = make([]float32, 3*plane)
	}
	out = out[:3*plane]
	for y := 0; y < BioSize; y++ {
		row := crop.Pix[y*crop.Stride:]
		for x := 0; x < BioSize; x++ {
			i := y*BioSize + x
			for c := 0; c < 3; c++ {
				out[c*plane+i] = float32((float64(row[x*4+c])/255 - clipMean[c]) / clipStd[c])
			}
		}
	}
	return out
}

// L2Normalise scales v to length 1 in place.
func L2Normalise(v []float32) error {
	sum := 0.0
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	norm := math.Sqrt(sum)
	if !(norm > 0) || math.IsInf(norm, 0) || math.IsNaN(norm) {
		return errors.New("birdid: the classifier gave an empty description")
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / norm)
	}
	return nil
}

// ZeroShot returns the probability of every species: softmax over
// scale x (embedding . text row).
func ZeroShot(embedding, text []float32, dim int, scale float64, p []float64) ([]float64, error) {
	if len(embedding) != dim || len(text) == 0 || len(text)%dim != 0 {
		return nil, fmt.Errorf("birdid: description has %d values and the text table %d, expected rows of %d", len(embedding), len(text), dim)
	}
	rows := len(text) / dim
	if cap(p) < rows {
		p = make([]float64, rows)
	}
	p = p[:rows]
	hi := math.Inf(-1)
	for r := 0; r < rows; r++ {
		row := text[r*dim : (r+1)*dim]
		dot := 0.0
		for k, e := range embedding {
			dot += float64(e) * float64(row[k])
		}
		p[r] = scale * dot
		hi = math.Max(hi, p[r])
	}
	sum := 0.0
	for r := range p {
		p[r] = math.Exp(p[r] - hi)
		sum += p[r]
	}
	for r := range p {
		p[r] /= sum
	}
	return p, nil
}

// TopK makes the stored candidate list, exactly as LiferList's StoredTopK does
// (rows that round to more than zero at 4 decimals, raw probability
// descending, equal ones by id, at most StoredMax, Round4, capped at 1). It
// sorts row numbers instead of building 11,172 candidates, and a test holds it
// equal to StoredTopK.
func TopK(p []float64, ids []string) []Candidate { return topCandidates(p, ids, StoredMax) }

// topCandidates is TopK with the cut at n candidates instead of StoredMax.
func topCandidates(p []float64, ids []string, n int) []Candidate {
	rows := make([]int, 0, 64)
	for r := range p {
		if Round4(p[r]) > 0 {
			rows = append(rows, r)
		}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if p[rows[a]] != p[rows[b]] {
			return p[rows[a]] > p[rows[b]]
		}
		return ids[rows[a]] < ids[rows[b]]
	})
	if len(rows) > n {
		rows = rows[:n]
	}
	out := make([]Candidate, len(rows))
	for i, r := range rows {
		out[i] = Candidate{ID: ids[r], P: math.Min(1, Round4(p[r]))}
	}
	return out
}
