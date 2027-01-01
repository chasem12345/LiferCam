package setup

// What the Settings page shows.

import (
	"context"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/box"
	"lifercam/internal/listen"
	"lifercam/internal/web"
)

// Overview gathers the Settings page.
func (s *Setup) Overview() web.Overview {
	c := s.current()
	s.mu.Lock()
	only := s.only
	s.mu.Unlock()
	health := map[string]box.Health{}
	var reconnects int64
	for _, h := range s.o.Box.Health() {
		health[h.Name] = h
		reconnects += h.Restarts
	}
	out := web.Overview{Only: only, Naming: web.NamingView{NameMin: c.NameMin, VisitGapSeconds: c.VisitGapSeconds},
		HomeAssistant: s.homeAssistantView(c.MQTT),
		KeepDays:      c.KeepPictureDays, KeepUnnamedDays: c.KeepUnnamedDays, Clips: c.Clips, ClipMaxGB: c.ClipMaxGB, ClipDays: c.KeepClipDays,
		ClipFolder: s.clipFolder(c), ClipFolderFixed: s.o.ClipFolderFlag != ""}
	out.HomeAssistant.ProxyFrom, out.HomeAssistant.ProxyFromFixed = s.proxyFrom(c), s.o.ProxyFromFlag != ""
	for _, cam := range c.Cameras {
		card := web.CameraCard{Name: cam.Name, State: web.CameraNotWatched, HasLarge: cam.LargeURL != "", FPS: cam.FPS, Windows: cam.Boxes(), WholePicture: cam.WholePicture}
		if h, ok := health[cam.Name]; ok {
			switch h.State {
			case box.Watching:
				card.State = web.CameraConnected
			case box.NoPicture:
				card.State = web.CameraNotConnected
			case box.Starting:
				card.State = web.CameraConnecting
			}
			card.Since, card.LastFrame, card.Failure = h.Since, h.LastFrame, h.Failure
			card.Width, card.Height = h.Width, h.Height
			card.Rate, card.Dropped, card.Reconnects = h.Rate, h.Dropped, h.Restarts
			card.LargeWidth, card.LargeHeight = h.LargeWidth, h.LargeHeight
		}
		out.Cameras = append(out.Cameras, card)
	}
	out.Sound.On, out.Sound.Model = c.Sound, c.SoundModel
	out.LogLevel = c.LogLevel
	out.SpeciesInfo = c.SpeciesInfo
	if s.o.Sound != nil {
		st := s.o.Sound.Status()
		out.Sound.Missing, out.Sound.Broken, out.Sound.LeftOut = st.Missing, st.Broken, st.LeftOut
		out.Sound.Window, out.Sound.Fetch = st.Window, st.Fetch
		heard := func(name string, mic bool, h listen.Health) {
			out.Sound.Cameras = append(out.Sound.Cameras, web.SoundCamera{Name: name, Mic: mic, State: h.State, Why: h.Why,
				Windows: h.Windows, Dropped: h.Dropped, WindowMS: h.WindowMS})
		}
		for _, cam := range c.Cameras {
			switch h, ok := health[cam.Name]; {
			case ok && !cam.Listens():
				out.Sound.Cameras = append(out.Sound.Cameras, web.SoundCamera{Name: cam.Name, Off: true})
			case ok && h.Sound != nil:
				heard(cam.Name, false, *h.Sound)
			}
		}
		mics := map[string]listen.Health{}
		for _, h := range s.o.Box.MicHealth() {
			mics[h.Name] = h.Sound
		}
		for _, m := range c.Mics {
			if h, ok := mics[m.Name]; ok {
				heard(m.Name, true, h)
			} else if !m.Listens() && only == "" {
				out.Sound.Cameras = append(out.Sound.Cameras, web.SoundCamera{Name: m.Name, Mic: true, Off: true})
			}
		}
	}
	for _, m := range c.Mics {
		card := web.MicCard{Name: m.Name, Listen: m.Listens()}
		card.Device, card.USB = m.Device()
		if !card.USB {
			card.Device = ""
		}
		out.Mics = append(out.Mics, card)
	}
	out.Place = placeView(c.Country, c.State, c.Species != "", s.o.Place.Info())
	out.Box = web.BoxView{Since: s.start, Reconnects: reconnects, CPUs: runtime.NumCPU()}
	out.Box.CoresBusy, out.Box.MemoryBytes, out.Box.HasProc = s.load.figures(s.o.Now())
	out.Box.Behind = s.load.behindNames()
	var finder, namer []float64
	for _, st := range s.o.Box.Status() {
		if st.FinderMS > 0 {
			finder = append(finder, st.FinderMS)
		}
		if st.NamerMS > 0 {
			namer = append(namer, st.NamerMS)
		}
	}
	out.Box.FinderMS, out.Box.NamerMS = mean(finder), mean(namer)
	return out
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

// areaNames are the English names of a country and a state, or their codes.
func areaNames(country, state string) (countryName, stateName string) {
	countryName, stateName = country, state
	for _, c := range birdid.CoveredCountries {
		if c.Code != country {
			continue
		}
		countryName = c.Name
		for _, st := range c.States {
			if st.Code == state {
				stateName = st.Name
			}
		}
	}
	return countryName, stateName
}

func placeView(country, state string, speciesList bool, info PlaceInfo) web.PlaceView {
	v := web.PlaceView{PackMissing: info.PackMissing, CountsFile: info.CountsFile, SpeciesList: speciesList,
		Species: info.Species, Month: info.Month, Follows: info.Follows}
	if country != "" && !info.CountsFile {
		v.Current = country + "|" + state
		countryName, stateName := areaNames(country, state)
		v.Area = countryName
		if state != "" {
			v.Area = stateName
		}
	}
	at := map[string]int{}
	for _, a := range info.Areas {
		countryName, stateName := areaNames(a.Country, a.State)
		i, ok := at[a.Country]
		if !ok {
			i = len(v.Groups)
			at[a.Country] = i
			v.Groups = append(v.Groups, web.PlaceGroup{Name: countryName})
		}
		choice := web.PlaceChoice{Value: a.Country + "|" + a.State, Name: stateName}
		if a.State == "" {
			choice.Name = countryName + " (whole country)"
		}
		v.Groups[i].Choices = append(v.Groups[i].Choices, choice)
	}
	for _, g := range v.Groups {
		slices.SortStableFunc(g.Choices, func(a, b web.PlaceChoice) int {
			// The whole country first, then by name.
			aw, bw := strings.HasSuffix(a.Value, "|"), strings.HasSuffix(b.Value, "|")
			switch {
			case aw && !bw:
				return -1
			case bw && !aw:
				return 1
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	// The order LiferList lists the countries in.
	order := func(name string) int {
		return slices.IndexFunc(birdid.CoveredCountries, func(c birdid.CoveredCountry) bool { return c.Name == name })
	}
	slices.SortStableFunc(v.Groups, func(a, b web.PlaceGroup) int { return order(a.Name) - order(b.Name) })
	if info.Credit.Counts != "" {
		credit := birdid.CreditForLiferCam(info.Credit)
		v.Credit = []string{credit.Counts, credit.List, credit.NotAffiliated}
		v.LicenseURL = credit.LicenseURL
	}
	return v
}

// ---- how the box is coping ----

const (
	sampleEvery = 30 * time.Second
	// behindAfter is how many pictures may be dropped between two samples
	// before the box is said to be falling behind.
	behindAfter = 5
)

type loadFigures struct {
	mu      sync.Mutex
	at      time.Time
	cpu     time.Duration // this program's processor time at at
	cores   float64
	sampled bool
	dropped map[string]int64
	behind  []string
}

func (l *loadFigures) begin(now time.Time) {
	l.at, l.dropped = now, map[string]int64{}
	l.cpu, _, _ = procSelf()
}

func (l *loadFigures) figures(now time.Time) (cores float64, memory int64, ok bool) {
	cpu, memory, ok := procSelf()
	l.mu.Lock()
	defer l.mu.Unlock()
	cores = l.cores
	if d := now.Sub(l.at); !l.sampled && d > 0 {
		cores = float64(cpu-l.cpu) / float64(d)
	}
	return cores, memory, ok
}

func (l *loadFigures) behindNames() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.behind)
}

// Sample notes what the processor did and which watched cameras dropped
// pictures since the last sample.
func (s *Setup) Sample() {
	health := s.o.Box.Health()
	cpu, _, ok := procSelf()
	now := s.o.Now()
	l := &s.load
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := now.Sub(l.at); ok && d > 0 {
		l.cores, l.sampled = float64(cpu-l.cpu)/float64(d), true
		l.at, l.cpu = now, cpu
	}
	l.behind = nil
	for _, h := range health {
		if h.State == box.Watching && h.Dropped-l.dropped[h.Name] >= behindAfter {
			l.behind = append(l.behind, h.Name)
		}
		l.dropped[h.Name] = h.Dropped
	}
}

// Watch samples now and then until ctx ends.
func (s *Setup) Watch(ctx context.Context) {
	t := time.NewTicker(sampleEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sample()
		}
	}
}

// procSelf reads this program's processor time and memory from /proc, which
// only Linux has.
func procSelf() (cpu time.Duration, memory int64, ok bool) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, 0, false
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0, false
	}
	// The program's name is in brackets and may hold spaces: count from the end
	// of it. utime and stime are then the 12th and 13th, in hundredths.
	text := string(stat)
	f := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	if len(f) < 13 {
		return 0, 0, false
	}
	user, err1 := strconv.ParseInt(f[11], 10, 64)
	system, err2 := strconv.ParseInt(f[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if rest, found := strings.CutPrefix(line, "VmRSS:"); found {
			if v := strings.Fields(rest); len(v) > 0 {
				kb, err := strconv.ParseInt(v[0], 10, 64)
				if err == nil {
					return time.Duration(user+system) * 10 * time.Millisecond, kb * 1024, true
				}
			}
		}
	}
	return 0, 0, false
}
