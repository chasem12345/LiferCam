package pick

import "image"

// workSide is the side, in pixels, that Sharpness looks at the middle of a
// crop at. A big crop is averaged down to about this size first. The namer
// shrinks every picture to 224 pixels, so the middle 60% of that is 134
// pixels: 128 is the same scale.
const workSide = 128

// Sharpness is how sharp the bird in a crop is: the variance of the
// 4-neighbour Laplacian of the luma (0..255) of the middle 60% of the crop,
// where the bird is and the background is not. Larger is sharper; a flat
// picture gives 0.
//
// To make the number comparable between crops of different size (a bird near
// the feeder gives a 600-pixel crop, a bird far away a 120-pixel one), the
// middle part is first averaged down by a whole factor so that it is about
// 128 pixels on its longer side; smaller parts are used as they are, never
// enlarged. Without this a big crop of a slightly soft bird would score as
// sharp as a small crop of a sharp one, because the Laplacian only sees detail
// at the scale of single pixels. A crop smaller than the working size is
// still scored on its own pixels, so tiny crops are not strictly comparable
// with large ones: that is a limit, and the Keeper's size term covers it.
func Sharpness(crop *image.RGBA) float64 { return SharpnessAt(crop, workSide) }

// SharpnessAt is Sharpness with another working size (the longer side, in
// pixels, that the middle of the crop is averaged down to).
func SharpnessAt(crop *image.RGBA, work int) float64 {
	if crop == nil || work < 3 {
		return 0
	}
	b := crop.Bounds()
	w, h := b.Dx(), b.Dy()
	// Middle 60%: from 20% to 80% in each direction.
	x0, x1 := w*20/100, w*80/100
	y0, y1 := h*20/100, h*80/100
	rw, rh := x1-x0, y1-y0
	if rw < 3 || rh < 3 {
		return 0
	}
	f := max(1, (max(rw, rh)+work/2)/work) // nearest whole factor
	pw, ph := rw/f, rh/f
	if pw < 3 || ph < 3 {
		return 0
	}
	luma := make([]float32, pw*ph)
	inv := 1 / float32(f*f*1000)
	for py := 0; py < ph; py++ {
		for px := 0; px < pw; px++ {
			var sum int
			for dy := 0; dy < f; dy++ {
				o := crop.PixOffset(b.Min.X+x0+px*f, b.Min.Y+y0+py*f+dy)
				p := crop.Pix[o : o+f*4]
				for i := 0; i+2 < len(p); i += 4 {
					sum += 299*int(p[i]) + 587*int(p[i+1]) + 114*int(p[i+2])
				}
			}
			luma[py*pw+px] = float32(sum) * inv
		}
	}
	// Variance of the Laplacian over the interior (every neighbour present).
	var s, s2 float64
	n := 0
	for y := 1; y < ph-1; y++ {
		for x := 1; x < pw-1; x++ {
			i := y*pw + x
			l := float64(luma[i-1] + luma[i+1] + luma[i-pw] + luma[i+pw] - 4*luma[i])
			s += l
			s2 += l * l
			n++
		}
	}
	mean := s / float64(n)
	v := s2/float64(n) - mean*mean
	if v < 0 {
		return 0
	}
	return v
}
