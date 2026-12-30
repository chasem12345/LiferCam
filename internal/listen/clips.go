package listen

// Keeping the sound of what was heard. Each ear holds the newest seconds of its
// camera's sound, and when a run of a species has been saved, the run's sound is
// cut out of them and handed to Options.Keep on a goroutine of its own, so that
// writing files never holds up the scoring. When that goroutine is behind, the
// sound of a run is skipped; the run itself is not.
//
// The sound is found by counting samples, not by the clock: the reader and the
// worker count the same samples, so a burst of late sound moves nothing.

import (
	"context"
	"encoding/binary"
	"sync"
	"time"

	"lifercam/internal/sound"
)

const (
	// clipMargin is the sound kept before a run's start and after its end.
	clipMargin = sound.SampleRate
	// clipMax is the longest sound kept for one run.
	clipMax = 20 * sound.SampleRate
	// ringLen is how much sound an ear holds, about 2.5 MB: the longest clip,
	// and room for a worker that is some windows behind the reader.
	ringLen = 40 * sound.SampleRate
	// pinAfter is how far back the best part of a long run may lie before it is
	// set aside, ahead of the ring writing over it.
	pinAfter = 25 * sound.SampleRate
	// keepQueue is how many runs' sound may wait to be written, at most about
	// 10 MB.
	keepQueue = 8
)

// samplesIn is how many samples a length of time holds.
func samplesIn(d time.Duration) int64 {
	return int64(d/time.Second)*sound.SampleRate + int64(d%time.Second)*sound.SampleRate/int64(time.Second)
}

// ring is the newest ringLen samples of one camera's sound, counted from the
// ear's start. The reader adds to it and the worker cuts from it.
type ring struct {
	mu    sync.Mutex
	buf   []int16 // made when the first sound arrives
	total int64   // samples added
	// breaks are the counts at which sound that does not follow on begins: a
	// stream opened again, or a gap. No clip reaches across one.
	breaks []int64
}

// add takes the next samples (16-bit little-endian) and returns the count after
// them.
func (r *ring) add(pcm []byte) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buf == nil {
		r.buf = make([]int16, ringLen)
	}
	for i := 0; i+1 < len(pcm); i += 2 {
		r.buf[r.total%ringLen] = int16(binary.LittleEndian.Uint16(pcm[i:]))
		r.total++
	}
	return r.total
}

// cutHere says the sound added next does not follow on from what is there.
func (r *ring) cutHere() {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Breaks older than the sound still held can no longer matter.
	for len(r.breaks) > 0 && r.breaks[0] <= r.total-ringLen {
		r.breaks = r.breaks[1:]
	}
	if n := len(r.breaks); n == 0 || r.breaks[n-1] != r.total {
		r.breaks = append(r.breaks, r.total)
	}
}

func (r *ring) count() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total
}

// cut copies the samples from from to to, as far as they are still held and
// follow on from the sample at anchor.
func (r *ring) cut(from, to, anchor int64) []int16 {
	r.mu.Lock()
	defer r.mu.Unlock()
	from = max(from, r.total-ringLen, 0)
	to = min(to, r.total)
	for _, b := range r.breaks {
		if b <= anchor {
			from = max(from, b)
		} else {
			to = min(to, b)
		}
	}
	if to <= from {
		return nil
	}
	out := make([]int16, to-from)
	at := from % ringLen
	n := copy(out, r.buf[at:])
	copy(out[n:], r.buf)
	return out
}

// openRun is what an ear remembers of a run that is still going: where it was
// heard best, and that part's sound once it is far enough back.
type openRun struct {
	best   float64
	from   time.Duration // the start of the run
	at     time.Duration // the start of the best window
	pinned []int16
}

// runSound follows one ear's runs. It is the worker's alone, but for the ring.
type runSound struct {
	ring   ring
	length int   // samples in one window of the model
	base   int64 // the ring's count at the start of the Listener's sound
	fed    int64 // samples given to the Listener since its last Break
	open   map[string]*openRun
}

// feed is told of samples about to be given to the Listener; end is the ring's
// count after them.
func (s *runSound) feed(n int, end int64) {
	if s.fed == 0 {
		s.base = end - int64(n)
	}
	s.fed += int64(n)
}

// restart is told that the Listener starts a new sound.
func (s *runSound) restart() {
	s.fed = 0
	clear(s.open)
}

// around is the sound to keep for a run that goes from start to end (ring
// counts) and was heard best in the window starting at best: the margins and
// the run, or when that is too long, clipMax of it around that window.
func around(start, end, best, window int64) (from, to int64) {
	from, to = start-clipMargin, end+clipMargin
	if to-from > clipMax {
		mid := best + window/2
		from = max(from, min(mid-clipMax/2, to-clipMax))
		to = from + clipMax
	}
	return from, to
}

// window notes where each species heard in a window has been heard best, and
// sets that part aside before the ring loses it.
func (s *runSound) window(w sound.WindowResult) {
	for _, h := range w.Hits {
		o := s.open[h.ID]
		if o == nil {
			o = &openRun{from: w.From}
			s.open[h.ID] = o
		}
		if h.P > o.best {
			o.best, o.at, o.pinned = h.P, w.From, nil
		}
	}
	total := s.ring.count()
	for _, o := range s.open {
		if o.pinned != nil {
			continue
		}
		// The part around the best window, as if the run went on long after it.
		best := s.base + samplesIn(o.at)
		from := max(best+int64(s.length)/2-clipMax/2, s.base+samplesIn(o.from)-clipMargin, s.base)
		if total-from > pinAfter {
			o.pinned = s.ring.cut(from, from+clipMax, best)
		}
	}
}

// take gives the sound of a run that has ended, nil when none is held, and
// forgets the run.
func (s *runSound) take(r sound.Run) []int16 {
	o := s.open[r.ID]
	delete(s.open, r.ID)
	if o == nil {
		return nil
	}
	start, end := s.base+samplesIn(r.From), s.base+samplesIn(r.To)
	from, to := around(start, end, s.base+samplesIn(o.at), int64(s.length))
	// The ring has written over the start of it: the part set aside has it.
	if from < s.ring.count()-ringLen && len(o.pinned) > 0 {
		return o.pinned
	}
	return s.ring.cut(from, to, start)
}

// kept is the sound of one run, waiting to be written.
type kept struct {
	camera string
	run    sound.Run
	pcm    []int16
}

// keeper writes what the worker hands it, one run at a time, until the queue is
// closed and empty.
func (h *Hub) keeper() {
	defer close(h.kept)
	for k := range h.keep {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := h.o.Keep(ctx, k.camera, k.run, k.pcm)
		cancel()
		if err != nil {
			h.o.Log.Warn("the sound of a bird heard could not be kept", "camera", k.camera, "error", err)
		}
	}
}

// keepRuns cuts the sound of runs that have been saved and queues it. It never
// waits. saved false only forgets them.
func (h *Hub) keepRuns(e *Ear, runs []sound.Run, saved bool) {
	if h.keep == nil {
		return
	}
	for _, r := range runs {
		pcm := e.sounds.take(r)
		if !saved || len(pcm) == 0 || r.Start.IsZero() {
			continue
		}
		select {
		case h.keep <- kept{e.cam.Name, r, pcm}:
		default:
			h.o.Log.Warn("writing sound is behind; the sound of one bird heard was not kept", "camera", e.cam.Name)
		}
	}
}
