package birdid

import (
	"fmt"
	"image"
	"sort"
)

// A second kind of bird finder, Ultralytics YOLO26, kept so that it can be
// measured against YOLOX. It takes the same 640x640 picture, but as red green
// blue values from 0 to 1. Nothing uses it unless Options names it.

// The kinds of finder Options.FinderKind may name.
const (
	FinderYOLOX  = "yolox" // what "" means too
	FinderYOLO26 = "yolo26"
)

const (
	cocoClasses = 80
	// One row of the one-to-many head for each box: its centre and size, then
	// a score for every class.
	yolo26Values = 4 + cocoClasses
	// One row of the one-to-one head: two corners, the score and the class.
	yolo26EndValues = 6
)

// DetPlanesRGB is DetPlanes for YOLO26: plane 0 red, 1 green, 2 blue, values
// 0..1. out is reused when it is large enough.
func DetPlanesRGB(det []byte, out []float32) ([]float32, error) {
	const plane = YoloxSize * YoloxSize
	if len(det) != 3*plane {
		return nil, fmt.Errorf("birdid: the finder picture has %d bytes, expected %d", len(det), 3*plane)
	}
	if cap(out) < 3*plane {
		out = make([]float32, 3*plane)
	}
	out = out[:3*plane]
	for i := 0; i < plane; i++ {
		out[i] = float32(det[i*3+2]) / 255
		out[plane+i] = float32(det[i*3+1]) / 255
		out[2*plane+i] = float32(det[i*3]) / 255
	}
	return out, nil
}

// letterboxRGB is Letterbox for YOLO26: the same picture and padding, as red
// green blue planes from 0 to 1.
func letterboxRGB(src *image.RGBA, out []float32) ([]float32, float64) {
	out, r := Letterbox(src, out)
	const plane = YoloxSize * YoloxSize
	for i := 0; i < plane; i++ {
		b, g, red := out[i], out[plane+i], out[2*plane+i]
		out[i], out[plane+i], out[2*plane+i] = red/255, g/255, b/255
	}
	return out, r
}

// yolo26Shape says whether shape is that of one of the two heads: 1x84x8400
// (one-to-many) or 1xNx6 (one-to-one, which needs no overlap removal).
func yolo26Shape(shape []int64) (oneToOne, ok bool) {
	if len(shape) != 3 || shape[0] != 1 {
		return false, false
	}
	if shape[1] == yolo26Values && shape[2] == yoloxAnchors {
		return false, true
	}
	return true, shape[1] > 0 && shape[2] == yolo26EndValues
}

// DecodeYOLO26 turns a YOLO26 answer of the given shape into bird boxes in
// photo pixels, best first. r is the scale from the photo to the finder
// picture, as for DecodeYOLOX.
//
// The one-to-many head (1x84x8400) is stored a value at a time across all the
// boxes: every centre x, then every centre y, and so on. The class scores are
// already between 0 and 1, and its boxes overlap, so they go through the same
// removal as YOLOX's. The one-to-one head (1xNx6) is one row a box, x0, y0,
// x1, y1, score, class, with the overlaps already gone.
func DecodeYOLO26(out []float32, shape []int64, r float64) ([]Detection, error) {
	oneToOne, ok := yolo26Shape(shape)
	if !ok || int64(len(out)) != shape[1]*shape[2] {
		return nil, fmt.Errorf("birdid: the bird finder gave %d values of shape %v that bird ID does not understand", len(out), shape)
	}
	var boxes []Box
	var scores []float64
	if oneToOne {
		for k := 0; k+yolo26EndValues <= len(out); k += yolo26EndValues {
			o := out[k : k+yolo26EndValues]
			score := float64(o[4])
			if !(score >= detMinScore) || o[5] != birdClass {
				continue
			}
			boxes = append(boxes, Box{float64(o[0]) / r, float64(o[1]) / r, float64(o[2]) / r, float64(o[3]) / r})
			scores = append(scores, score)
		}
		// Already one box a bird: only put the best first.
		dets := make([]Detection, len(boxes))
		for i := range boxes {
			dets[i] = Detection{Score: scores[i], Box: boxes[i]}
		}
		sort.SliceStable(dets, func(a, b int) bool { return dets[a].Score > dets[b].Score })
		return dets, nil
	}
	const n = yoloxAnchors
	bird := out[(4+birdClass)*n : (5+birdClass)*n]
	for i, s := range bird {
		score := float64(s)
		if !(score >= detMinScore) {
			continue
		}
		cx, cy := float64(out[i]), float64(out[n+i])
		w, h := float64(out[2*n+i]), float64(out[3*n+i])
		boxes = append(boxes, Box{(cx - w/2) / r, (cy - h/2) / r, (cx + w/2) / r, (cy + h/2) / r})
		scores = append(scores, score)
	}
	keep := nms(boxes, scores)
	dets := make([]Detection, len(keep))
	for i, j := range keep {
		dets[i] = Detection{Score: scores[j], Box: boxes[j]}
	}
	return dets, nil
}
