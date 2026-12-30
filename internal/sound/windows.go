// Package sound names birds from sound with Perch 2.0, the model LiferList
// already uses on its servers. The window, calibration and merge rules are
// LiferList's (the same owner's project), re-expressed in Go; docs/sound.md
// has the contract. The models run through internal/ort, so the package holds
// no cgo of its own.
//
// The live program listens with it (internal/listen), and cmd/lcsound runs it
// on files.
package sound

// The model's audio: 32 kHz mono, one window of 5 s, a new window every 2.5 s.
const (
	SampleRate = 32_000
	Window     = 5 * SampleRate
	Hop        = Window / 2
	// TailMin: at the end of a file, sound left over after the last full
	// window gets a window of its own only when there is more than this.
	TailMin = SampleRate
	// TargetPeak is the level each window is brought to before the model.
	TargetPeak = 0.25
)

// WindowStarts returns where the windows of a finished sound of length
// samples begin: full windows every Hop; one more taken from the end when
// more than TailMin is left over; and for a sound shorter than one window, a
// single window at 0 that is padded with zeros.
func WindowStarts(length int) []int {
	var out []int
	start := 0
	for start+Window <= length {
		out = append(out, start)
		start += Hop
	}
	if len(out) == 0 || (start < length && length-(start-Hop+Window) > TailMin) {
		out = append(out, max(length-Window, 0))
	}
	return out
}

// Normalise scales a window in place so that its loudest sample is at
// TargetPeak, in float32 arithmetic, and returns the peak it had before. A
// window of zeros is left as it is. It is applied after a window is cut, so
// every window has its own scale; the model's graph does not normalise.
func Normalise(w []float32) float32 {
	peak := Peak(w)
	if peak > 0 {
		scale := float32(TargetPeak / max(float64(peak), 1e-12))
		for i := range w {
			w[i] *= scale
		}
	}
	return peak
}

// Peak is the largest magnitude in w.
func Peak(w []float32) float32 {
	var peak float32
	for _, v := range w {
		peak = max(peak, v, -v)
	}
	return peak
}

// Windower cuts sound that arrives in pieces into windows, keeping only the
// newest Window samples. Add gives the full windows of both a file and an
// endless stream; Tail, at the end of a file only, gives the last window of
// the file rules.
type Windower struct {
	ring  []float32 // the newest Window samples, circular
	total int       // samples added since the start or the last Reset
	next  int       // full windows given so far
	cut   []float32 // the window handed out
}

// NewWindower makes an empty Windower.
func NewWindower() *Windower {
	return &Windower{ring: make([]float32, Window), cut: make([]float32, Window)}
}

// Total is how many samples have been added.
func (w *Windower) Total() int { return w.total }

// Add takes the next samples of the sound and calls emit for every window
// they complete, with the window's first sample counted from the start of the
// sound. The slice is only good during the call. An error from emit stops Add
// and is returned; the samples after that window are dropped.
func (w *Windower) Add(samples []float32, emit func(start int, window []float32) error) error {
	for len(samples) > 0 {
		end := w.next*Hop + Window
		pos := w.total % Window
		n := min(len(samples), end-w.total, Window-pos)
		copy(w.ring[pos:], samples[:n])
		samples = samples[n:]
		w.total += n
		if w.total == end {
			start := w.next * Hop
			w.next++
			if err := emit(start, w.newest(Window)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Tail calls emit for the window the end of a file still owes, if any: the
// whole of a file shorter than one window, padded with zeros, or the last
// Window samples when more than TailMin is left after the last full window.
// An empty file gives nothing.
func (w *Windower) Tail(emit func(start int, window []float32) error) error {
	if w.total == 0 {
		return nil
	}
	if w.next == 0 {
		return emit(0, w.newest(w.total))
	}
	if left := w.total - ((w.next-1)*Hop + Window); left > TailMin {
		return emit(w.total-Window, w.newest(Window))
	}
	return nil
}

// Reset starts a new sound.
func (w *Windower) Reset() { w.total, w.next = 0, 0 }

// newest copies the last n samples (n <= Window, n <= total) into the front
// of a window and zeros the rest.
func (w *Windower) newest(n int) []float32 {
	from := (w.total - n) % Window
	k := copy(w.cut[:n], w.ring[from:])
	copy(w.cut[k:n], w.ring)
	clear(w.cut[n:])
	return w.cut
}
