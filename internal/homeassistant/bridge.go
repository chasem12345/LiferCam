// Package homeassistant shows the box in Home Assistant over MQTT: its latest
// bird and picture, an event for each visit and for birds heard, the day's
// numbers, a sensor for each species on the feeder list and one for each camera.
//
// Everything runs on the bridge's own goroutine. The cameras only hand it a
// closed visit, which never waits; while the broker is away, visits are dropped
// from a short queue and states are simply worked out again once it is back.
// The only place anything is sent is the broker in the settings.
package homeassistant

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"lifercam/internal/config"
	"lifercam/internal/core"
	"lifercam/internal/mqtt"
	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// Names turns a species id into words (web.NameBook).
type Names interface {
	Common(id string) string
	Scientific(id string) string
}

// Options are what a Bridge needs.
type Options struct {
	Store *store.Store
	Names Names
	// Cameras lists the cameras in the settings and whether each is being
	// watched. May be nil.
	Cameras func() []Camera
	// DataDir is where the box's identity is kept.
	DataDir string

	Log *slog.Logger
	Loc *time.Location   // nil = the computer's
	Now func() time.Time // nil = time.Now

	// The waits, for tests: how often the figures are worked out again (60 s)
	// and the cameras looked at (5 s), the least time between two workings out
	// (10 s), the reconnect wait (5 s) and the longest wait after Home
	// Assistant says it is back (3 s).
	Refresh, CameraEvery, MinGap, Backoff, BirthDelay time.Duration
}

// Status is how the link is doing. It holds no address, user name or password.
type Status struct {
	On        bool
	Connected bool
	Since     time.Time // since when, when Connected
	Problem   string    // the last thing that went wrong, "" when nothing has
}

const (
	queueMax = 32
	// eventLife is how old a visit may be and still fire its event: an
	// automation that runs long after the bird left would mislead.
	eventLife = 2 * time.Minute
	// pictureMax is larger than any crop the program writes.
	pictureMax = 8 << 20
	sendTime   = 10 * time.Second
	// newEvery is how often a species still waiting for a yes says "new
	// species" again. Until the owner answers on Check every one of its visits
	// is one of a new species; an alert at each would be a flood.
	newEvery = 24 * time.Hour
)

type closedVisit struct {
	run, id string
	at      time.Time
}

// Bridge keeps Home Assistant up to date. It does nothing until Apply turns it
// on.
type Bridge struct {
	o    Options
	stop context.CancelFunc
	ctx  context.Context
	done chan struct{}
	// visits wakes the connection when a visit has closed, hears when a run
	// of sound has; tests carries the Settings page's test alerts to it.
	visits chan struct{}
	hears  chan struct{}
	tests  chan testRequest

	mu     sync.Mutex
	cfg    config.MQTT
	cancel context.CancelFunc // ends the connection made with cfg
	queue  []closedVisit
	heard  []heardRun
	status Status
	// saidNew is when each species last fired "new species". Touched only by
	// the one goroutine that sends.
	saidNew map[string]time.Time
	// saidHeard is when each camera last fired Bird heard for a species, and
	// sent the events of today, species by species. The same goroutine's.
	saidHeard map[heardKey]time.Time
	sent      map[string][]past
}

// New makes a bridge, off until Apply.
func New(o Options) *Bridge {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Loc == nil {
		o.Loc = time.Local
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.Refresh, time.Minute)
	def(&o.CameraEvery, 5*time.Second)
	def(&o.MinGap, 10*time.Second)
	def(&o.Backoff, 5*time.Second)
	def(&o.BirthDelay, 3*time.Second)
	ctx, stop := context.WithCancel(context.Background())
	b := &Bridge{o: o, ctx: ctx, stop: stop, done: make(chan struct{}),
		visits: make(chan struct{}, 1), saidNew: map[string]time.Time{},
		hears: make(chan struct{}, 1), tests: make(chan testRequest, 1),
		saidHeard: map[heardKey]time.Time{}, sent: map[string][]past{}}
	go b.run()
	return b
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Apply takes the settings in force. A change applies at once. It never waits.
func (b *Bridge) Apply(cfg config.MQTT) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cfg == b.cfg {
		return
	}
	b.cfg = cfg
	b.status = Status{On: cfg.On}
	if !cfg.On {
		b.queue, b.heard = nil, nil
	}
	if b.cancel != nil {
		b.cancel()
	}
}

// Visit is told of every visit of a live run that has closed and been saved.
// It never waits: when the queue is full the oldest is dropped.
func (b *Bridge) Visit(run string, v core.Visit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.cfg.On {
		return
	}
	if len(b.queue) >= queueMax {
		b.queue = b.queue[1:]
	}
	b.queue = append(b.queue, closedVisit{run, v.ID, b.o.Now()})
	signal(b.visits)
}

func (b *Bridge) take() []closedVisit {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.queue
	b.queue = nil
	return q
}

// Status is how the link is doing.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

// Close sends what is waiting, says the box is going and ends. It takes no
// longer than a few seconds, broker or no broker.
func (b *Bridge) Close() {
	b.stop()
	<-b.done
}

func (b *Bridge) run() {
	defer close(b.done)
	for b.ctx.Err() == nil {
		b.mu.Lock()
		cfg := b.cfg
		ctx, cancel := context.WithCancel(b.ctx)
		b.cancel = cancel
		b.mu.Unlock()
		if cfg.On {
			b.connect(ctx, cfg)
		}
		<-ctx.Done() // until the settings change or the program ends
		cancel()
	}
}

// report sets the status, unless the settings have changed since ctx was made.
func (b *Bridge) report(ctx context.Context, s Status) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() == nil {
		b.status = s
	}
}

// connect keeps a connection with these settings until ctx ends.
func (b *Bridge) connect(ctx context.Context, cfg config.MQTT) {
	last := ""
	failed := func(err error) {
		b.report(ctx, Status{On: true, Problem: err.Error()})
		if err.Error() != last { // one line a new problem, not one a try
			last = err.Error()
			b.o.Log.Warn("Home Assistant: no connection to the broker; trying again", "why", last)
		}
	}
	var id *identity
	for id == nil {
		var err error
		if id, err = loadIdentity(b.o.DataDir); err != nil {
			failed(err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}
	t := topics{box: id.BoxID, prefix: cfg.Prefix}
	mqtt.Keeper{
		Options: options(cfg, id.BoxID, &mqtt.Message{Topic: t.availability(), Payload: []byte("offline"), QoS: 1, Retain: true}),
		Session: func(ctx context.Context, c *mqtt.Client) {
			s := &session{b: b, c: c, cfg: cfg, t: t, id: id, sent: map[string][32]byte{}}
			err := s.run(ctx, func() {
				last = ""
				b.report(ctx, Status{On: true, Connected: true, Since: b.o.Now()})
				b.o.Log.Info("Home Assistant: connected to the broker")
			})
			if err != nil && ctx.Err() == nil && c.Err() == nil {
				// Not the connection: say what, and start afresh.
				b.o.Log.Warn("Home Assistant: the states could not be sent", "error", err)
			}
		},
		Failed:     failed,
		BackoffMin: b.o.Backoff,
		BackoffMax: max(time.Minute, b.o.Backoff),
	}.Run(ctx)
}

func options(cfg config.MQTT, clientID string, will *mqtt.Message) mqtt.Options {
	return mqtt.Options{Address: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), TLS: cfg.TLS,
		ClientID: clientID, User: cfg.User, Password: cfg.Password, Will: will}
}

// Test tries to connect with these settings and leaves again. The error is a
// plain sentence.
func Test(ctx context.Context, cfg config.MQTT) error {
	// A name of its own, so that the running link is not thrown off.
	c, err := mqtt.Dial(ctx, options(cfg, "lifercamT"+randomHex(), nil))
	if err != nil {
		return err
	}
	c.Disconnect()
	return nil
}

// session is one connection's doings.
type session struct {
	b   *Bridge
	c   *mqtt.Client
	cfg config.MQTT
	t   topics
	id  *identity
	// sent is what the broker has from this connection, so that only what
	// changed is sent again.
	sent map[string][32]byte
	// shown is when the visit behind Last bird began.
	shown time.Time
	// announce says the removed components must be said again.
	announce bool
	last     time.Time // when the figures were last worked out
}

// send publishes at QoS 1, retained, unless the broker has these bytes already.
func (s *session) send(topic string, payload []byte) error {
	sum := sha256.Sum256(payload)
	if was, ok := s.sent[topic]; ok && was == sum {
		return nil
	}
	if err := s.publish(topic, payload, true); err != nil {
		return err
	}
	s.sent[topic] = sum
	return nil
}

func (s *session) publish(topic string, payload []byte, retain bool) error {
	// Its own time limit: the goodbyes are sent after the session has ended.
	ctx, cancel := context.WithTimeout(context.Background(), sendTime)
	defer cancel()
	return s.c.Publish(ctx, mqtt.Message{Topic: topic, Payload: payload, QoS: 1, Retain: retain})
}

func (s *session) run(ctx context.Context, up func()) error {
	if err := s.c.Subscribe(ctx, s.t.birth(), 1); err != nil {
		if errors.Is(err, mqtt.ErrSubscribe) {
			s.b.o.Log.Warn("Home Assistant: the broker does not let this user listen for Home Assistant starting again")
		} else {
			return err
		}
	}
	all := func() error {
		s.sent, s.shown, s.announce = map[string][32]byte{}, time.Time{}, true
		if err := s.refresh(); err != nil {
			return err
		}
		return s.publish(s.t.availability(), []byte("online"), true)
	}
	if err := all(); err != nil {
		return err
	}
	up()

	refresh := time.NewTicker(s.b.o.Refresh)
	defer refresh.Stop()
	cameras := time.NewTicker(s.b.o.CameraEvery)
	defer cameras.Stop()
	var soon, birth <-chan time.Time
	signal(s.b.visits) // any that closed while there was no connection
	signal(s.b.hears)
	for {
		var err error
		select {
		case <-ctx.Done():
			if s.c.Err() == nil {
				if s.b.ctx.Err() != nil {
					err = s.events() // the visits the closing cameras ended
					if err == nil {
						_, err = s.heardEvents() // and what they had heard
					}
				}
				s.publish(s.t.availability(), []byte("offline"), true) //nolint:errcheck // the will is the fallback
			}
			return err
		case <-s.c.Done():
			return s.c.Err()
		case m := <-s.c.Messages():
			if m.Topic == s.t.birth() && string(m.Payload) == "online" {
				birth = time.After(rand.N(s.b.o.BirthDelay))
			}
		case <-birth:
			birth = nil
			err = all()
		case <-s.b.visits:
			err = s.events()
			if soon == nil {
				soon = time.After(max(0, s.b.o.MinGap-time.Since(s.last)))
			}
		case <-s.b.hears:
			// Only an event brings the figures forward: a bird that sings all
			// morning must not have them worked out every few seconds.
			var fired bool
			if fired, err = s.heardEvents(); fired && soon == nil {
				soon = time.After(max(0, s.b.o.MinGap-time.Since(s.last)))
			}
		case req := <-s.b.tests:
			if time.Now().Before(req.until) {
				req.reply <- s.testAlert()
			}
		case <-soon:
			soon = nil
			err = s.refresh()
		case <-refresh.C:
			err = s.refresh()
		case <-cameras.C:
			err = s.cameraStates(false)
		}
		if err != nil {
			if s.c.Err() != nil {
				return s.c.Err()
			}
			// Not the connection (the database, say): the next refresh tries again.
			s.b.o.Log.Warn("Home Assistant: the states could not be worked out; trying again", "error", err)
		}
	}
}

// events fires the Bird visit event of each closed visit that has a name, with
// Last bird and its picture brought up to date first, so that an automation
// started by the event finds them.
func (s *session) events() error {
	for _, q := range s.b.take() {
		if s.b.o.Now().Sub(q.at) > eventLife {
			continue
		}
		e, ok, err := s.b.o.Store.EffVisitByID(q.run, q.id)
		if err != nil {
			return err
		}
		if !ok || e.Species == "" {
			continue
		}
		onList := e.Counted
		if !onList {
			others, err := s.b.o.Store.NewestCounted(e.Species, 1)
			if err != nil {
				return err
			}
			onList = len(others) > 0
		}
		kind, away := EventVisit, 0
		if !onList {
			// Once a day at most; its other visits are plain visits that say
			// on_list false.
			if last, said := s.b.saidNew[e.Species]; !said || e.Start.Sub(last) >= newEvery || e.Start.Before(last) {
				kind = EventNewSpecies
				s.b.saidNew[e.Species] = e.Start
			}
		} else {
			delete(s.b.saidNew, e.Species)
			// The day page's rule, asked of the visit before this one, so only the
			// first visit after the absence says "back".
			before, ok, err := s.b.o.Store.LastCountedBefore("", e.Species, e.Start)
			if err != nil {
				return err
			}
			if ok {
				if away = stats.BackAfter(before, e.Start, s.b.o.Loc); away > 0 {
					kind = EventBack
				}
			}
		}
		bd := birdOf(e, s.b.o.Names, s.cfg.PageURL, onList, s.b.o.Loc)
		now := s.b.o.Now()
		if !e.Start.Before(s.shown) {
			if err := s.lastBird(e, bd); err != nil {
				return err
			}
		}
		if err := s.publish(s.t.of(keyEvent), event(kind, away, bd, s.b.earlier(e.Species, now)), false); err != nil {
			return err
		}
		s.b.remember(e.Species, past{now, kind, e.Camera})
	}
	return nil
}

// lastBird sends Last bird and its picture.
func (s *session) lastBird(e store.EffVisit, bd bird) error {
	s.shown = e.Start
	if jpeg := s.picture(e.BestFile); jpeg != nil {
		if err := s.send(s.t.of(keyPicture), jpeg); err != nil {
			return err
		}
	}
	return s.send(s.t.of(keyLast), marshal(bd))
}

// picture reads a visit's picture, nil when there is none to be had.
func (s *session) picture(file string) []byte {
	if file == "" || !filepath.IsLocal(filepath.FromSlash(file)) {
		return nil
	}
	path := filepath.Join(s.b.o.Store.MediaDir(), filepath.FromSlash(file))
	if st, err := os.Stat(path); err != nil || st.Size() == 0 || st.Size() > pictureMax {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return raw
}

func (s *session) cameras() []Camera {
	if s.b.o.Cameras == nil {
		return nil
	}
	return s.b.o.Cameras()
}

// cameraStates sends each camera's state. A camera added to or taken out of
// the settings needs the discovery message first, so everything is worked out
// again; inRefresh says that has just been done.
func (s *session) cameraStates(inRefresh bool) error {
	cams := s.cameras()
	if !inRefresh {
		have := map[string]bool{}
		for key := range s.id.Components {
			if strings.HasPrefix(key, cameraPrefix) {
				have[key] = true
			}
		}
		same := len(have) == len(cams)
		for _, c := range cams {
			same = same && have[cameraPrefix+safeKey(c.Name)]
		}
		if !same {
			return s.refresh()
		}
	}
	for _, c := range cams {
		state := "OFF"
		if c.Watching {
			state = "ON"
		}
		if err := s.send(s.t.of(cameraPrefix+safeKey(c.Name)), []byte(state)); err != nil {
			return err
		}
	}
	return nil
}

// refresh works out every figure from the store and sends what changed. When
// the store cannot be read nothing is sent, so nothing is taken away by
// mistake.
func (s *session) refresh() error {
	s.last = time.Now()
	f, err := stats.LoadFeeder(s.b.o.Store, s.b.o.Now(), s.b.o.Loc)
	if err != nil {
		return err
	}
	species := sortedKeys(f.Species)
	comps := components(s.t, species, s.b.o.Names, s.cameras())
	if err := s.announceDevice(comps); err != nil {
		return err
	}
	feeder, err := s.b.o.Store.Feeder()
	if err != nil {
		return err
	}
	heard, err := s.refreshHeard(feeder)
	if err != nil {
		return err
	}
	if err := s.send(s.t.totals(), totals(f, heard.today)); err != nil {
		return err
	}
	for _, id := range species {
		state, err := s.addHeard(speciesState(id, f.Species[id], s.b.o.Names, s.b.o.Loc), id, heard)
		if err != nil {
			return err
		}
		if err := s.send(s.t.of(speciesPrefix+safeKey(id)), state); err != nil {
			return err
		}
	}
	if err := s.cameraStates(true); err != nil {
		return err
	}
	if f.Newest.Species != "" {
		e, ok, err := s.b.o.Store.EffVisitByID(f.Newest.Run, f.Newest.ID)
		if err != nil || !ok {
			return err
		}
		_, onList := f.Species[e.Species]
		return s.lastBird(e, birdOf(e, s.b.o.Names, s.cfg.PageURL, onList, s.b.o.Loc))
	}
	// No visit has a name (any more).
	s.shown = time.Time{}
	if _, had := s.sent[s.t.of(keyPicture)]; had {
		if err := s.send(s.t.of(keyPicture), nil); err != nil {
			return err
		}
	}
	return s.send(s.t.of(keyLast), noBird())
}

// announceDevice sends the discovery message when it changed. A component that
// has gone is first given as its platform only, then left out, which is Home
// Assistant's way of removing one.
func (s *session) announceDevice(comps map[string]component) error {
	now := map[string]string{}
	for key, c := range comps {
		now[key] = c["platform"].(string)
	}
	var left []string
	dirty := false
	for _, key := range sortedKeys(s.id.Components) {
		if _, ok := now[key]; !ok {
			s.id.Removed[key] = s.id.Components[key]
			left = append(left, key)
		}
	}
	for key := range now {
		_, had := s.id.Components[key]
		_, was := s.id.Removed[key]
		dirty = dirty || !had || was
		delete(s.id.Removed, key)
	}
	// Remembered before it is sent: what is announced and forgotten could never
	// be taken away.
	if dirty || len(left) > 0 {
		s.id.Components = now
		if err := s.id.save(s.b.o.DataDir); err != nil {
			s.b.o.Log.Warn("Home Assistant: " + err.Error())
		}
	}
	topic := s.t.discovery()
	gone := map[string]string{}
	if s.announce {
		gone = s.id.Removed
	} else {
		for _, key := range left {
			gone[key] = s.id.Removed[key]
		}
	}
	// Home Assistant ignores the removal of a component it has not heard of
	// since it started, so after connecting, or when it has started again, what
	// has gone is described once more before it is taken away.
	if s.announce && len(gone) > 0 {
		whole := maps.Clone(comps)
		for key, platform := range gone {
			whole[key] = stub(s.t, key, platform, s.b.o.Names)
		}
		if err := s.publish(topic, discovery(s.t, s.cfg.PageURL, whole, nil), true); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		if err := s.publish(topic, discovery(s.t, s.cfg.PageURL, comps, gone), true); err != nil {
			return err
		}
		delete(s.sent, topic)
	}
	s.announce = false
	if err := s.send(topic, discovery(s.t, s.cfg.PageURL, comps, nil)); err != nil {
		return err
	}
	// What a removed component last said is not left lying on the broker.
	for _, key := range left {
		delete(s.sent, s.t.of(key))
		if err := s.publish(s.t.of(key), nil, true); err != nil {
			return err
		}
	}
	return nil
}
