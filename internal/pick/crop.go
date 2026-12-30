// Package pick keeps the best few pictures of each tracked bird, for naming
// and for showing.
//
// Cutting a picture out of a frame costs time and memory, and a bird that
// sits at the feeder for a minute is seen in hundreds of frames. The Keeper
// answers "is this frame worth cutting?" before any pixels are touched, and
// keeps only the few best, spread out in time.
package pick

import (
	"image"
	"math"

	"golang.org/x/image/draw"

	"lifercam/internal/core"
)

// cropMargin is the share of the box's longer side added on each side of the
// bird, so wings and tail that the box clips are in the picture.
const cropMargin = 0.125

// SquareRect is the square around a box that the namer wants: its side is the
// box's longer side plus 12.5% on each side, but never more than the frame's
// longer side; it is centred on the box and shifted to stay inside the frame
// where it fits. Where the square is wider (or taller) than the frame it is
// centred on the frame in that direction and reaches outside it. Edges are
// rounded half to even, so the two edges of one side may round differently
// and the result can be one pixel off square.
//
// A box or frame with a coordinate that is not a finite number gives the
// empty rectangle.
func SquareRect(box core.Box, frameW, frameH int) image.Rectangle {
	w, h := float64(frameW), float64(frameH)
	for _, v := range box {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return image.Rectangle{}
		}
	}
	cx, cy := (box[0]+box[2])/2, (box[1]+box[3])/2
	side := math.Min(math.Max(box[2]-box[0], box[3]-box[1])*(1+2*cropMargin), math.Max(w, h))
	left := (w - side) / 2
	if side <= w {
		left = math.Min(math.Max(cx-side/2, 0), w-side)
	}
	top := (h - side) / 2
	if side <= h {
		top = math.Min(math.Max(cy-side/2, 0), h-side)
	}
	return image.Rect(
		int(math.RoundToEven(left)), int(math.RoundToEven(top)),
		int(math.RoundToEven(left+side)), int(math.RoundToEven(top+side)))
}

// Cut cuts SquareRect(box) out of the frame into a new image that owns its
// pixels (the frame's buffer is reused after Release). Where the square
// reaches outside the frame the picture is black. If the longer side of the
// square is more than maxSide the picture is shrunk to maxSide with a
// Catmull-Rom filter; maxSide <= 0 means no limit.
//
// It returns nil for a nil frame, a frame with no size or too few bytes, or a
// box that gives an empty square.
func Cut(f *core.Frame, box core.Box, maxSide int) *image.RGBA {
	if f == nil || f.W <= 0 || f.H <= 0 || len(f.RGB) < f.W*f.H*3 {
		return nil
	}
	r := SquareRect(box, f.W, f.H)
	if r.Empty() {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	copyRGB(img, f, r)
	if maxSide <= 0 || max(r.Dx(), r.Dy()) <= maxSide {
		return img
	}
	scale := float64(maxSide) / float64(max(r.Dx(), r.Dy()))
	dw := max(1, int(math.RoundToEven(float64(r.Dx())*scale)))
	dh := max(1, int(math.RoundToEven(float64(r.Dy())*scale)))
	small := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	return small
}

// CutImage is Cut for a picture that is already an image: it cuts
// SquareRect(box) out of src (box in src's own pixels, src's top left taken as
// 0,0) into a new image, black where the square reaches outside src, shrunk to
// maxSide when larger. It returns nil for a nil or empty src or a box that
// gives an empty square.
func CutImage(src *image.RGBA, box core.Box, maxSide int) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	r := SquareRect(box, sw, sh)
	if r.Empty() {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	fillBlack(img.Pix)
	in := r.Intersect(image.Rect(0, 0, sw, sh))
	for y := in.Min.Y; y < in.Max.Y; y++ {
		from := src.PixOffset(src.Bounds().Min.X+in.Min.X, src.Bounds().Min.Y+y)
		to := img.PixOffset(in.Min.X-r.Min.X, y-r.Min.Y)
		copy(img.Pix[to:to+in.Dx()*4], src.Pix[from:from+in.Dx()*4])
	}
	if maxSide <= 0 || max(r.Dx(), r.Dy()) <= maxSide {
		return img
	}
	scale := float64(maxSide) / float64(max(r.Dx(), r.Dy()))
	dw := max(1, int(math.RoundToEven(float64(r.Dx())*scale)))
	dh := max(1, int(math.RoundToEven(float64(r.Dy())*scale)))
	small := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	return small
}

// copyRGB fills img (sized like r) from the frame's RGB bytes: row by row,
// no per-pixel interface calls. Pixels outside the frame are opaque black.
func copyRGB(img *image.RGBA, f *core.Frame, r image.Rectangle) {
	// The columns of the square that lie inside the frame.
	x0 := max(r.Min.X, 0)
	x1 := min(r.Max.X, f.W)
	for y := 0; y < r.Dy(); y++ {
		dst := img.Pix[y*img.Stride : y*img.Stride+r.Dx()*4]
		sy := r.Min.Y + y
		if sy < 0 || sy >= f.H || x0 >= x1 {
			fillBlack(dst)
			continue
		}
		fillBlack(dst[:(x0-r.Min.X)*4])
		fillBlack(dst[(x1-r.Min.X)*4:])
		src := f.RGB[(sy*f.W+x0)*3 : (sy*f.W+x1)*3]
		out := dst[(x0-r.Min.X)*4 : (x1-r.Min.X)*4]
		for i, j := 0, 0; i+2 < len(src); i, j = i+3, j+4 {
			out[j], out[j+1], out[j+2], out[j+3] = src[i], src[i+1], src[i+2], 255
		}
	}
}

func fillBlack(p []byte) {
	for i := 0; i+3 < len(p); i += 4 {
		p[i], p[i+1], p[i+2], p[i+3] = 0, 0, 0, 255
	}
}
