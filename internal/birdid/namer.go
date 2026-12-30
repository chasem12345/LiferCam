package birdid

import (
	"errors"
	"fmt"
	"image"
	"math"

	"golang.org/x/image/draw"

	"lifercam/internal/core"
)

// This file is the arithmetic that is new in LiferCam: turning the finder
// picture's bytes into planes, shrinking a ready-made crop, matching a
// description against only the species that can be here, and averaging the
// answers of several crops of one bird. It needs no model.

// DetPlanes turns core.Frame.Det (640x640, 3 bytes a pixel, blue green red)
// into the finder's input: 1x3x640x640 float planes, plane 0 blue, 1 green,
// 2 red, values 0..255. out is reused when it is large enough.
func DetPlanes(det []byte, out []float32) ([]float32, error) {
	const plane = core.DetSize * core.DetSize
	if len(det) != 3*plane {
		return nil, fmt.Errorf("birdid: the finder picture has %d bytes, expected %d", len(det), 3*plane)
	}
	if cap(out) < 3*plane {
		out = make([]float32, 3*plane)
	}
	out = out[:3*plane]
	for i := 0; i < plane; i++ {
		out[i] = float32(det[i*3])
		out[plane+i] = float32(det[i*3+1])
		out[2*plane+i] = float32(det[i*3+2])
	}
	return out, nil
}

// Resize224 shrinks (or stretches) a crop that is already the square around
// one bird to 224x224 with the cubic (Catmull-Rom) filter Crop224 uses. The
// crop must be opaque. For a crop that lies wholly inside its picture the
// result equals Crop224 on the picture with that rectangle.
func Resize224(crop *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, BioSize, BioSize))
	draw.CatmullRom.Scale(out, out.Bounds(), crop, crop.Bounds(), draw.Src, nil)
	return out
}

// ZeroShotMasked is ZeroShot over only the rows in allowed: the softmax runs
// across the allowed rows, so they sum to 1, and every other row gets 0 and
// can never win. A nil allowed means every row, exactly ZeroShot.
func ZeroShotMasked(embedding, text []float32, dim int, scale float64, allowed *Allowed, p []float64) ([]float64, error) {
	if allowed == nil {
		return ZeroShot(embedding, text, dim, scale, p)
	}
	if len(embedding) != dim || len(text) == 0 || len(text)%dim != 0 {
		return nil, fmt.Errorf("birdid: description has %d values and the text table %d, expected rows of %d", len(embedding), len(text), dim)
	}
	if len(allowed.rows) == 0 {
		return nil, errors.New("birdid: no species are allowed")
	}
	rows := len(text) / dim
	if cap(p) < rows {
		p = make([]float64, rows)
	}
	p = p[:rows]
	clear(p)
	hi := math.Inf(-1)
	for _, r := range allowed.rows {
		if r < 0 || r >= rows {
			return nil, fmt.Errorf("birdid: allowed row %d is outside the %d species", r, rows)
		}
		row := text[r*dim : (r+1)*dim]
		dot := 0.0
		for k, e := range embedding {
			dot += float64(e) * float64(row[k])
		}
		p[r] = scale * dot
		hi = math.Max(hi, p[r])
	}
	sum := 0.0
	for _, r := range allowed.rows {
		p[r] = math.Exp(p[r] - hi)
		sum += p[r]
	}
	for _, r := range allowed.rows {
		p[r] /= sum
	}
	return p, nil
}

// MeanProbs is the plain mean of probability vectors of the same length. The
// result is a new slice.
func MeanProbs(vs [][]float64) ([]float64, error) {
	if len(vs) == 0 {
		return nil, errors.New("birdid: no probabilities to average")
	}
	mean := make([]float64, len(vs[0]))
	for i, v := range vs {
		if len(v) != len(mean) {
			return nil, fmt.Errorf("birdid: probability vector %d has %d values, expected %d", i, len(v), len(mean))
		}
		for r, x := range v {
			mean[r] += x
		}
	}
	n := float64(len(vs))
	for r := range mean {
		mean[r] /= n
	}
	return mean, nil
}

// meanEmbedding is the L2-normalised mean of L2-normalised embeddings.
func meanEmbedding(vs [][]float32) ([]float32, error) {
	if len(vs) == 0 {
		return nil, errors.New("birdid: no embeddings to average")
	}
	sum := make([]float64, len(vs[0]))
	for i, v := range vs {
		if len(v) != len(sum) {
			return nil, fmt.Errorf("birdid: embedding %d has %d values, expected %d", i, len(v), len(sum))
		}
		for k, x := range v {
			sum[k] += float64(x)
		}
	}
	mean := make([]float32, len(sum))
	for k, x := range sum {
		mean[k] = float32(x / float64(len(vs)))
	}
	if err := L2Normalise(mean); err != nil {
		return nil, err
	}
	return mean, nil
}

// argmax is the row of the largest value (the first on a tie).
func argmax(p []float64) int {
	best := 0
	for r := range p {
		if p[r] > p[best] {
			best = r
		}
	}
	return best
}
