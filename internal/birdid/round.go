package birdid

import "math"

// JSMathRound is JavaScript's Math.round: halves go toward +infinity (so -2.5
// gives -2). It is not floor(x+0.5): for 0.49999999999999994 that sum rounds
// up to 1 in float64, while Math.round gives 0. NaN, infinities and zeros come
// back as they are, and -0.5 <= x < 0 gives -0 (Math.round(-0.2) is -0), as
// does x = -0.
//
// The fractional part x - floor(x) is exact for x >= 0, for x <= -1 and for
// -1 < x <= -0.5. For -0.5 < x < 0 the difference x + 1 can round, but it is
// monotone and 0.5 is representable, so the result is still at least 0.5 and
// the comparison with 0.5 is still right.
func JSMathRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f := math.Floor(x)
	r := f
	if x-f >= 0.5 {
		r = f + 1
	}
	if r == 0 && math.Signbit(x) {
		return math.Copysign(0, -1)
	}
	return r
}

// Round4 is LiferList's server rounding: Math.round(p * 1e4) / 1e4.
// It is not toFixed(4). The
// product p*1e4 is a float64, exactly as JavaScript computes it.
func Round4(p float64) float64 { return JSMathRound(float64(p*1e4)) / 1e4 }
