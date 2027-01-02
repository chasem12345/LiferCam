package homeassistant

// Birds heard: the Bird heard event, the Last heard sensor and the heard
// figures. A detection heard is a full detection, as a visit is: a species
// first heard waits for the owner's yes on Check as one first seen does, and
// the Bird heard event then says new_species (at most once a day, as visits
// do). Only species seen have a species sensor; what was heard is in its
// attributes. A species the owner ruled out at the feeder is left out, as on
// the pages.

import (
	"math"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// The kinds of Bird heard event.
const (
	EventHeard      = "heard"
	EventFirstHeard = "first_heard" // the first time ever at this box
	EventHeardBack  = "heard_back"  // heard again after stats.BackAfterDays or more
)

const (
	keyHeard      = "bird_heard"
	keyLastHeard  = "last_heard"
	keyHeardToday = "species_heard_today"

	// heardQuiet is how long a camera says nothing more of a species after its
	// Bird heard event: a bird that sings all morning is one bird.
	heardQuiet = 10 * time.Minute
	// ruledOutLook is how far back Last heard looks past species ruled out.
	ruledOutLook = 200
)

type heardRun struct {
	run string
	h   store.Heard
	at  time.Time // when it was handed over
}

type heardKey struct{ camera, species string }

// Heard is told of every run of sound of a live run, once it is saved. It never
// waits: when the queue is full the oldest is dropped.
func (b *Bridge) Heard(run string, h store.Heard) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.cfg.On {
		return
	}
	if len(b.heard) >= queueMax {
		b.heard = b.heard[1:]
	}
	b.heard = append(b.heard, heardRun{run, h, b.o.Now()})
	signal(b.hears)
}

func (b *Bridge) takeHeard() []heardRun {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.heard
	b.heard = nil
	return q
}

// heardBird is what is said of one run: the attributes of Last heard and of the
// Bird heard event.
type heardBird struct {
	SpeciesID  string  `json:"species_id"`
	Common     string  `json:"common_name"`
	Scientific string  `json:"scientific_name"`
	Camera     string  `json:"camera"`
	When       string  `json:"when"`
	Sure       float64 `json:"sure"` // 0 to 1
	OnList     bool    `json:"on_list"`
	Path       string  `json:"path"` // as bird.Path
}

// noHeard is the state of Last heard when nothing has been heard.
func noHeard() []byte { return []byte(`{"common_name":null}`) }

// heardBirdOf says what is said of a run. on_list is true when the species is
// on the feeder list: answered yes, or with a visit that counted.
func (s *session) heardBirdOf(h store.Heard, feeder map[string]store.FeederRow) (heardBird, error) {
	onList := feeder[h.Species].Answer == store.AnswerYes
	if !onList {
		seen, err := s.b.o.Store.NewestCounted(h.Species, 1)
		if err != nil {
			return heardBird{}, err
		}
		onList = len(seen) > 0
	}
	b := heardBird{SpeciesID: h.Species, Common: s.b.o.Names.Common(h.Species), Scientific: s.b.o.Names.Scientific(h.Species),
		Camera: h.Camera, When: h.Start.In(s.b.o.Loc).Format(time.RFC3339), Sure: math.Round(h.P*1000) / 1000, OnList: onList, Path: "/heard"}
	if b.Common == "" {
		b.Common = h.Species
	}
	return b, nil
}

// heardEvents fires the Bird heard event of each finished run that is due one,
// and says whether any was.
func (s *session) heardEvents() (fired bool, err error) {
	for _, q := range s.b.takeHeard() {
		h := q.h
		now := s.b.o.Now()
		key := heardKey{h.Camera, h.Species}
		if now.Sub(q.at) > eventLife {
			continue
		}
		if last, said := s.b.saidHeard[key]; said && now.Sub(last) >= 0 && now.Sub(last) < heardQuiet {
			continue
		}
		run, ok, err := s.b.o.Store.RunByID(q.run)
		if err != nil {
			return fired, err
		}
		if !ok || run.Mode != "live" {
			continue
		}
		feeder, err := s.b.o.Store.Feeder()
		if err != nil {
			return fired, err
		}
		if feeder[h.Species].Answer == store.AnswerNever {
			continue
		}
		before, ever, err := s.b.o.Store.HeardBefore(h.Species, h.Start)
		if err != nil {
			return fired, err
		}
		kind := EventHeard
		switch {
		case !ever:
			kind = EventFirstHeard
		case stats.BackAfter(before, h.Start, s.b.o.Loc) > 0:
			kind = EventHeardBack
		}
		bd, err := s.heardBirdOf(h, feeder)
		if err != nil {
			return fired, err
		}
		if !bd.OnList {
			// Waiting for the owner's yes, as a species first seen does: "new
			// species" once a day at most, shared with its visits.
			if last, said := s.b.saidNew[h.Species]; !said || h.Start.Sub(last) >= newEvery || h.Start.Before(last) {
				kind = EventNewSpecies
				s.b.saidNew[h.Species] = h.Start
			}
		} else {
			delete(s.b.saidNew, h.Species)
		}
		if err := s.send(s.t.of(keyLastHeard), marshal(bd)); err != nil {
			return fired, err
		}
		m := fields(marshal(bd))
		m["event_type"] = kind
		m["earlier"] = s.b.earlier(h.Species, now)
		if kind == EventNewSpecies {
			m["path"] = "/check" // the yes is given there
		}
		if err := s.publish(s.t.of(keyHeard), marshal(m), false); err != nil {
			return fired, err
		}
		s.b.saidHeard[key] = now
		s.b.remember(h.Species, past{now, kind, h.Camera})
		fired = true
	}
	return fired, nil
}

// heardFigures are how often each species was heard, for the sensors.
type heardFigures struct {
	week, month, byDay map[string]int // byDay: today
	today              int            // species heard today
}

// refreshHeard sends Last heard and works out the heard figures.
func (s *session) refreshHeard(feeder map[string]store.FeederRow) (f heardFigures, err error) {
	now := s.b.o.Now().In(s.b.o.Loc)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.b.o.Loc)
	// The same calendar days as visits_7d and visits_30d.
	since := func(days int) (map[string]int, error) {
		heard, err := s.b.o.Store.HeardIn("", midnight.AddDate(0, 0, 1-days), time.Time{})
		if err != nil {
			return nil, err
		}
		out := map[string]int{}
		for _, h := range heard {
			if feeder[h.Species].Answer != store.AnswerNever {
				out[h.Species] = h.Times
			}
		}
		return out, nil
	}
	today, err := since(1)
	if err != nil {
		return f, err
	}
	f.today, f.byDay = len(today), today
	if f.week, err = since(7); err != nil {
		return f, err
	}
	if f.month, err = since(30); err != nil {
		return f, err
	}
	newest, err := s.b.o.Store.NewestHeard(ruledOutLook)
	if err != nil {
		return f, err
	}
	for _, h := range newest {
		if feeder[h.Species].Answer == store.AnswerNever {
			continue
		}
		bd, err := s.heardBirdOf(h, feeder)
		if err != nil {
			return f, err
		}
		return f, s.send(s.t.of(keyLastHeard), marshal(bd))
	}
	return f, s.send(s.t.of(keyLastHeard), noHeard())
}

// addHeard puts a species' heard figures into its sensor's attributes.
// last_heard is null for one never heard.
func (s *session) addHeard(state []byte, id string, f heardFigures) ([]byte, error) {
	m := fields(state)
	m["heard_7d"], m["heard_30d"], m["last_heard"] = f.week[id], f.month[id], nil
	m["heard_today"] = f.byDay[id]
	end, ok, err := s.b.o.Store.HeardUntil(id)
	if err != nil {
		return nil, err
	}
	if ok {
		m["last_heard"] = end.In(s.b.o.Loc).Format(time.RFC3339)
	}
	return marshal(m), nil
}
