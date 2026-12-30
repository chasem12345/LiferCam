// Package visit groups finished, named tracks into visits.
//
// A visit is one species' stay at one camera: all the tracks of that species
// where the gap between one track ending and the next starting is at most
// Options.Gap. The NVR software used before split one bird's stay into many
// short events; here one stay is one visit however often the bird hops away
// and back.
//
// Tracks arrive when they end, so a long track can arrive after a short one
// that started later, and can bridge two visits that were separate until then.
// The Assembler is built for that: it keeps visits open until it is sure no
// track still being followed could join them (see Tick), merges open visits
// when a late track bridges them, and never touches a visit once it has closed.
//
// The Assembler reads no clock and uses no random numbers: time comes in as
// arguments, so a replay gives the same visits at any speed.
package visit

import (
	"sort"
	"time"

	"lifercam/internal/core"
)

// Kind says what happened to a visit.
type Kind int

const (
	// Opened: a new visit exists. Its ID will never change.
	Opened Kind = iota + 1
	// Updated: an open visit changed (a track joined, or visits merged).
	Updated
	// Closed: the visit is final and will never be reported again.
	Closed
)

func (k Kind) String() string {
	switch k {
	case Opened:
		return "opened"
	case Updated:
		return "updated"
	case Closed:
		return "closed"
	}
	return "unknown"
}

// Event reports one change to one visit, with a snapshot of the whole visit
// (its slices are the caller's to keep).
type Event struct {
	Kind  Kind
	Visit core.Visit
	// Merged lists the IDs of open visits that were merged into this one by
	// this event. They get no Closed event of their own: they simply cease to
	// exist, and a caller that stored them on Opened should drop them.
	Merged []string
}

// Options are the tuning numbers of an Assembler. Start from DefaultOptions.
// New replaces a Gap that is not positive by the default; the bool is taken as
// given.
type Options struct {
	// Gap is the longest pause between two tracks of one species that still
	// counts as one visit. Default 30 s.
	Gap time.Duration
	// AbsorbUnknown: an unnamed track that overlaps or lies within Gap of
	// exactly one open named visit of its camera, and of no other named
	// visit, joins that visit instead of an "unknown bird" visit (it is very
	// likely the same bird seen badly). It extends the visit's time and track
	// list but never raises its Count and never supplies its Best shot or P.
	// Default true.
	AbsorbUnknown bool
	// MinHits and MinDuration: a track below either is ignored, unless it is
	// named with P of at least StrongP. Defaults 2 and 0 (no minimum).
	MinHits     int
	MinDuration time.Duration
	// StrongP is the probability that lets a short named track through.
	// Default 0.80.
	StrongP float64
}

// DefaultOptions returns the documented defaults.
func DefaultOptions() Options {
	return Options{Gap: 30 * time.Second, AbsorbUnknown: true, MinHits: 2, StrongP: 0.80}
}

// Stats counts what the Assembler has done.
type Stats struct {
	Added    int // tracks given to Add
	Ignored  int // below the minimum evidence
	Absorbed int // unnamed tracks that joined a named visit
	Opened   int // visits opened
	Merged   int // open visits merged into another
	Closed   int // visits closed
}

// Assembler builds visits. It is not safe for concurrent use.
type Assembler struct {
	o       Options
	open    []*openVisit // in the order they were opened
	nextSeq int
	stats   Stats
}

type member struct {
	tr       core.Track
	absorbed bool // an unnamed track taken into a named visit
}

type openVisit struct {
	id         string
	seq        int
	camera     string
	species    string
	members    []member
	start, end time.Time
}

// New makes an Assembler.
func New(o Options) *Assembler {
	if o.Gap <= 0 {
		o.Gap = DefaultOptions().Gap
	}
	if o.MinHits < 0 {
		o.MinHits = 0
	}
	return &Assembler{o: o}
}

// Stats returns the counters so far.
func (a *Assembler) Stats() Stats { return a.stats }

// within says whether the track lies within Gap of the visit (overlap counts).
func (a *Assembler) within(v *openVisit, tr core.Track) bool {
	return tr.Start.Sub(v.end) <= a.o.Gap && v.start.Sub(tr.End) <= a.o.Gap
}

// visitID is camera, start (UTC), species or "unknown", joined with "-". It is
// built once, when the visit opens, from its first track's start, and never
// changes: an earlier-starting track that joins later, or a merge, keeps it.
func visitID(camera string, start time.Time, species string) string {
	if species == "" {
		species = "unknown"
	}
	return camera + "-" + start.UTC().Format("20060102T150405.000") + "-" + species
}

// Add puts a finished track into a visit and reports what changed: an Opened
// event when it started a visit, otherwise an Updated event for the visit it
// joined (or for the visit that resulted from merging several), or nothing
// when the track was ignored.
func (a *Assembler) Add(tr core.Track) []Event {
	a.stats.Added++
	named := tr.Species != ""
	if tr.Hits < a.o.MinHits || tr.End.Sub(tr.Start) < a.o.MinDuration {
		if !(named && tr.P >= a.o.StrongP) {
			a.stats.Ignored++
			return nil
		}
	}

	// An unnamed track next to exactly one named visit is probably that bird.
	if !named && a.o.AbsorbUnknown {
		var only *openVisit
		n := 0
		for _, v := range a.open {
			if v.camera == tr.Camera && v.species != "" && a.within(v, tr) {
				only = v
				n++
			}
		}
		if n == 1 {
			only.add(tr, true)
			a.stats.Absorbed++
			return []Event{{Kind: Updated, Visit: only.snapshot()}}
		}
	}

	var near []*openVisit
	for _, v := range a.open {
		if v.camera == tr.Camera && v.species == tr.Species && a.within(v, tr) {
			near = append(near, v)
		}
	}
	if len(near) == 0 {
		v := &openVisit{
			id:     visitID(tr.Camera, tr.Start, tr.Species),
			seq:    a.nextSeq,
			camera: tr.Camera, species: tr.Species,
		}
		a.nextSeq++
		v.add(tr, false)
		a.open = append(a.open, v)
		a.stats.Opened++
		return []Event{{Kind: Opened, Visit: v.snapshot()}}
	}

	// Join the oldest; fold any others into it (the track bridges them).
	target := near[0] // a.open is in opening order, so this is the oldest
	var merged []string
	for _, v := range near[1:] {
		for _, m := range v.members {
			target.add(m.tr, m.absorbed)
		}
		merged = append(merged, v.id)
		a.remove(v)
		a.stats.Merged++
	}
	target.add(tr, false)
	return []Event{{Kind: Updated, Visit: target.snapshot(), Merged: merged}}
}

func (a *Assembler) remove(v *openVisit) {
	for i, o := range a.open {
		if o == v {
			a.open = append(a.open[:i], a.open[i+1:]...)
			return
		}
	}
}

// Tick closes the visits that are over and returns a Closed event for each,
// oldest first. now is the time of the newest frame (not the wall clock), so
// replays work. oldestAliveStart is the start of the oldest track still being
// followed (zero when none is).
//
// A visit is closed when its End is more than Gap before now, unless a track
// that started before End+Gap is still alive: that track, when it ends, may
// belong to this visit or bridge it to another, and a closed visit never
// changes. The rule is applied across cameras (one time is given), which only
// keeps visits open a little longer than needed. A caller should leave tracks
// it treats as decoys (track.Active.Still) out of oldestAliveStart; one that
// lived for ever would hold every visit open.
func (a *Assembler) Tick(now, oldestAliveStart time.Time) []Event {
	var out []core.Visit
	keep := a.open[:0]
	for _, v := range a.open {
		over := now.Sub(v.end) > a.o.Gap
		blocked := !oldestAliveStart.IsZero() && oldestAliveStart.Before(v.end.Add(a.o.Gap))
		if over && !blocked {
			out = append(out, v.snapshot())
			continue
		}
		keep = append(keep, v)
	}
	a.open = keep
	return a.closed(out)
}

// Flush closes every open visit (shutdown, end of a replay), oldest first.
func (a *Assembler) Flush() []Event {
	var out []core.Visit
	for _, v := range a.open {
		out = append(out, v.snapshot())
	}
	a.open = nil
	return a.closed(out)
}

func (a *Assembler) closed(vs []core.Visit) []Event {
	sort.SliceStable(vs, func(i, j int) bool {
		if !vs[i].Start.Equal(vs[j].Start) {
			return vs[i].Start.Before(vs[j].Start)
		}
		return vs[i].ID < vs[j].ID
	})
	var ev []Event
	for _, v := range vs {
		ev = append(ev, Event{Kind: Closed, Visit: v})
		a.stats.Closed++
	}
	return ev
}

func (v *openVisit) add(tr core.Track, absorbed bool) {
	if len(v.members) == 0 || tr.Start.Before(v.start) {
		v.start = tr.Start
	}
	if len(v.members) == 0 || tr.End.After(v.end) {
		v.end = tr.End
	}
	v.members = append(v.members, member{tr, absorbed})
}

// snapshot builds the public Visit from the members.
//
//   - Start and End are the earliest start and latest end of all members.
//   - Area is that of the longest member (the earlier of two as long).
//   - Count is the most own (not absorbed) tracks alive at one moment, from a
//     sweep over their real intervals; a track that ends at the instant
//     another starts does not overlap it.
//   - P is the highest own track P.
//   - Best is the shot with the highest Quality x its track's P over the own
//     tracks of a named visit. An "unknown" visit has no P to weigh by, so
//     there Best is the shot with the highest Quality alone. Absorbed tracks
//     never supply Best or P. Ties go to the earlier track.
func (v *openVisit) snapshot() core.Visit {
	ms := append([]member(nil), v.members...)
	sort.SliceStable(ms, func(i, j int) bool {
		if !ms[i].tr.Start.Equal(ms[j].tr.Start) {
			return ms[i].tr.Start.Before(ms[j].tr.Start)
		}
		return ms[i].tr.ID < ms[j].tr.ID
	})
	out := core.Visit{
		ID: v.id, Camera: v.camera, Species: v.species,
		Start: v.start, End: v.end,
	}
	var own []core.Track
	bestScore := -1.0
	longest := time.Duration(-1)
	for _, m := range ms {
		out.Tracks = append(out.Tracks, m.tr.ID)
		// Where the visit was: where its longest sighting was.
		if d := m.tr.End.Sub(m.tr.Start); d > longest {
			longest, out.Area = d, m.tr.Area
		}
		if m.absorbed {
			continue
		}
		own = append(own, m.tr)
		if m.tr.P > out.P {
			out.P = m.tr.P
		}
		w := m.tr.P
		if v.species == "" {
			w = 1
		}
		for _, s := range m.tr.Shots {
			if q := s.Quality * w; q > bestScore {
				bestScore, out.Best = q, s
			}
		}
	}
	out.Count = maxOverlap(own)
	return out
}

// maxOverlap is the most tracks alive at one moment. At one instant, ends are
// counted before starts, so a track ending as another starts is not an
// overlap; a track of no length counts with whatever is alive at its instant.
func maxOverlap(trs []core.Track) int {
	type ev struct {
		t     time.Time
		order int // 0 end, 1 start, 2 end of a zero-length track
		d     int
	}
	var evs []ev
	for _, tr := range trs {
		endOrder := 0
		if !tr.End.After(tr.Start) {
			endOrder = 2
		}
		evs = append(evs, ev{tr.Start, 1, 1}, ev{tr.End, endOrder, -1})
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if !evs[i].t.Equal(evs[j].t) {
			return evs[i].t.Before(evs[j].t)
		}
		return evs[i].order < evs[j].order
	})
	cur, best := 0, 0
	for _, e := range evs {
		cur += e.d
		best = max(best, cur)
	}
	return best
}
