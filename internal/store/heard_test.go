package store

import (
	"slices"
	"testing"
	"time"
)

func heardRun(camera, species string, start time.Time, length time.Duration) Heard {
	return Heard{Camera: camera, Species: species, Start: start, End: start.Add(length), P: 0.8, Windows: 3}
}

func TestWhatWasHeardIsReadByDaySpeciesAndMoment(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	live := beginRun(t, s, t0, "live")
	later := beginRun(t, s, t0.Add(24*time.Hour), "live")
	replay := beginRun(t, s, t0.Add(48*time.Hour), "replay")
	save := func(run string, h ...Heard) {
		t.Helper()
		if err := s.SaveHeard(run, h); err != nil {
			t.Fatal(err)
		}
	}
	save(live, heardRun("feeder", "wren", t0, 10*time.Second), heardRun("feeder", "jay", t0.Add(time.Minute), 5*time.Second),
		heardRun("feeder", "wren", t0.Add(time.Hour), 5*time.Second), heardRun("yard", "crow", t0.Add(time.Minute), 5*time.Second))
	save(later, heardRun("feeder", "wren", t0.Add(24*time.Hour), 5*time.Second))
	save(replay, heardRun("feeder", "owl", t0, 5*time.Second))

	day, err := s.HeardIn("", t0.Add(-time.Hour), t0.Add(12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(day) != 3 || day[0].Species != "wren" || day[0].Times != 2 || !day[0].First.Equal(t0) || !day[0].Last.Equal(t0.Add(time.Hour+5*time.Second)) {
		t.Errorf("the day: %+v", day)
	}
	wren, ok, err := s.HeardOf("wren")
	if err != nil || !ok || wren.Times != 3 || !wren.First.Equal(t0) || !wren.Last.Equal(t0.Add(24*time.Hour+5*time.Second)) {
		t.Errorf("the wren: %+v %v %v", wren, ok, err)
	}
	if _, ok, _ := s.HeardOf("owl"); ok {
		t.Error("a replay's sound was counted")
	}
	// A run that ends just as the stretch starts counts; another camera's and a
	// replay's do not.
	near, err := s.HeardNear("feeder", t0.Add(10*time.Second), t0.Add(time.Minute))
	if err != nil || !slices.Equal(near, []string{"wren", "jay"}) {
		t.Errorf("near: %v %v", near, err)
	}
	if near, _ = s.HeardNear("feeder", t0.Add(11*time.Second), t0.Add(59*time.Second)); len(near) != 0 {
		t.Errorf("between two runs: %v", near)
	}
	last, ok, err := s.LastHeard()
	if err != nil || !ok || !last.Equal(t0.Add(24*time.Hour)) {
		t.Errorf("last heard %v %v %v", last, ok, err)
	}
	// Each counted detection of the live runs, one by one: a held one, a
	// replay's and those of a species with no yes are left out.
	for _, id := range []string{"crow", "jay", "wren", "kite"} {
		if err := s.SetFeeder(id, AnswerYes); err != nil {
			t.Fatal(err)
		}
	}
	save(live, Heard{Camera: "feeder", Species: "kite", Start: t0.Add(2 * time.Hour), End: t0.Add(2*time.Hour + time.Second), Held: true})
	var each []string
	if err := s.EachHeard(t0, t0.Add(12*time.Hour), func(c Counted) { each = append(each, c.Species+" "+c.Start.UTC().Format("15:04")) }); err != nil {
		t.Fatal(err)
	}
	slices.Sort(each)
	if want := []string{"crow 10:01", "jay 10:01", "wren 10:00", "wren 11:00"}; !slices.Equal(each, want) {
		t.Errorf("each heard: %v, want %v", each, want)
	}
}

func TestAStoreThatHeardNothingSaysSo(t *testing.T) {
	s := open(t)
	if _, ok, err := s.LastHeard(); ok || err != nil {
		t.Error(ok, err)
	}
	if h, err := s.HeardIn("", time.Time{}, time.Time{}); len(h) != 0 || err != nil {
		t.Error(h, err)
	}
}

func TestARunOfSoundSavedAgainKeepsItsRowAndItsMark(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := beginRun(t, s, t0, "live")
	if err := s.SaveHeard(run, []Heard{heardRun("feeder", "wren", t0, 5*time.Second)}); err != nil {
		t.Fatal(err)
	}
	first, err := s.HeardRuns(run, time.Time{}, time.Time{})
	if err != nil || len(first) != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	if err := s.SetNotBird(first[0].ID, true); err != nil {
		t.Fatal(err)
	}
	// The same run again, longer and surer.
	again := heardRun("feeder", "wren", t0, 15*time.Second)
	again.P, again.Windows = 0.95, 7
	if err := s.SaveHeard(run, []Heard{again}); err != nil {
		t.Fatal(err)
	}
	got, err := s.HeardRuns(run, time.Time{}, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if g := got[0]; g.ID != first[0].ID || !g.NotBird || !g.End.Equal(t0.Add(15*time.Second)) || g.P != 0.95 || g.Windows != 7 {
		t.Errorf("saved again: %+v, first %+v", g, first[0])
	}
}
