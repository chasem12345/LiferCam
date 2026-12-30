package sound

// The one-off rule is LiferCam's own, like the rare-bird rule (rare.go). Both
// sound models now and then give one window a passing score for a bird that is
// seldom recorded in the place: on one morning at an Oklahoma feeder in
// December, a Mountain Bluebird, a Lapland Longspur, a Least Sandpiper and a
// Sandhill Crane. Such a bird has to be heard twice before it counts.

import "time"

const (
	// UnlikelyShare is the share of a state's records for the month under
	// which a species is unlikely there and one window of it is not enough:
	// one record in 500. It is twice RareShare on purpose. RareShare raises the
	// floor, which a confident wrong window still passes, and of the four
	// birds above only the Lapland Longspur is under it (0.0008; the others
	// 0.0010, 0.0016 and 0.0018).
	UnlikelyShare = 0.002
	// ConfirmWindows is how many windows an unlikely species must be heard in,
	ConfirmWindows = 2
	// ConfirmWithin this long of each other, to count. The windows of a model
	// overlap by half, so two windows side by side can hold the same call.
	ConfirmWithin = 10 * time.Minute
)

// Unlikely says whether a species that can be heard here (HeardHere) is one
// that a single window is not enough for. Without a table for the state and
// month no species is.
func Unlikely(p PlaceData, id string) bool {
	share, known := p.MonthShare(id)
	return known && share < UnlikelyShare
}

// OneOff applies the one-off rule to the runs of one camera (or one file), in
// the order they close. It is not safe for use from several goroutines.
type OneOff struct {
	// Unlikely says which species the rule is for; nil means none.
	Unlikely func(id string) bool
	recent   map[string][]oneOffRun
}

type oneOffRun struct {
	run  Run
	last time.Time // the start of its last window
}

// Judge sets Held on each run of runs that does not count yet, and returns the
// runs held by an earlier call that count now, oldest first and with Held
// cleared. Runs without clock times are timed by From, so all of them must be
// of one sound.
func (o *OneOff) Judge(runs []Run) (released []Run) {
	for i := range runs {
		r := &runs[i]
		r.Held = false
		if o.Unlikely == nil || !o.Unlikely(r.ID) {
			continue
		}
		first := r.Start
		if first.IsZero() {
			first = time.Unix(0, 0).Add(r.From)
		}
		last := first.Add(r.Last - r.From)
		if o.recent == nil {
			o.recent = map[string][]oneOffRun{}
		}
		near := o.recent[r.ID][:0]
		windows := r.Windows
		for _, e := range o.recent[r.ID] {
			if first.Sub(e.last) <= ConfirmWithin {
				near = append(near, e)
				windows += e.run.Windows
			}
		}
		if windows >= ConfirmWindows {
			for j := range near {
				e := &near[j].run
				if !e.Held {
					continue
				}
				e.Held = false
				// One of this same call is put right where it is; an earlier
				// call's is handed back.
				if k := sameRun(runs[:i], *e); k >= 0 {
					runs[k].Held = false
				} else {
					released = append(released, *e)
				}
			}
		} else {
			r.Held = true
		}
		o.recent[r.ID] = append(near, oneOffRun{*r, last})
	}
	return released
}

func sameRun(runs []Run, r Run) int {
	for i, x := range runs {
		if x.ID == r.ID && x.From == r.From && x.Start.Equal(r.Start) {
			return i
		}
	}
	return -1
}
