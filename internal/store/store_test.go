package store

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
)

func crop(c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	return img
}

func track(id int64, cam string, start time.Time, dur time.Duration, species string, p float64) core.Track {
	return core.Track{
		ID: id, Camera: cam, Start: start, End: start.Add(dur), Hits: 7, MaxScore: 0.8,
		Species: species, P: p, Candidates: []core.Candidate{{ID: species, P: p}},
		Shots: []core.Shot{
			{Time: start.Add(dur / 2), Box: core.Box{10, 20, 110, 220}, FrameW: 1920, FrameH: 1080, Score: 0.8, Sharp: 3, Quality: 0.9, Crop: crop(color.RGBA{200, 10, 10, 255})},
			{Time: start.Add(dur / 4), Box: core.Box{12, 22, 112, 222}, FrameW: 1920, FrameH: 1080, Score: 0.7, Sharp: 2, Quality: 0.5, Crop: crop(color.RGBA{10, 200, 10, 255})},
		},
	}
}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTrackAndVisitRoundTrip(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := NewRunID(t0, "replay")
	if err := s.BeginRun(Run{ID: run, Started: t0, Mode: "replay", Source: "clip.mkv"}); err != nil {
		t.Fatal(err)
	}
	tr := track(1, "feeder", t0, 8*time.Second, "avibase-AAAA0001", 0.91)
	if err := s.SaveTrack(run, tr, ""); err != nil {
		t.Fatal(err)
	}
	weak := track(2, "feeder", t0.Add(time.Minute), time.Second, "", 0)
	if err := s.SaveTrack(run, weak, "ignored"); err != nil {
		t.Fatal(err)
	}
	v := core.Visit{ID: "feeder-20261223T100000.000-avibase-AAAA0001", Camera: "feeder", Species: tr.Species, P: tr.P,
		Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{1}, Best: tr.Shots[0]}
	if err := s.SaveVisit(run, v, false); err != nil {
		t.Fatal(err)
	}
	// Saving it again, closed, updates the same row.
	v.End = v.End.Add(5 * time.Second)
	if err := s.SaveVisit(run, v, true); err != nil {
		t.Fatal(err)
	}

	got, err := s.Visits(run, t0.Add(-time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d visits, want 1", len(got))
	}
	g := got[0]
	if !g.Closed || g.Count != 1 || g.Species != tr.Species || !g.End.Equal(v.End) || g.Tracks != 1 {
		t.Fatalf("visit came back wrong: %+v", g)
	}
	if g.BestFile == "" {
		t.Fatal("the visit has no picture")
	}
	if _, err := os.Stat(filepath.Join(s.MediaDir(), filepath.FromSlash(g.BestFile))); err != nil {
		t.Fatalf("the visit's picture is not on disk: %v", err)
	}

	vr, tracks, ok, err := s.Visit(run, v.ID)
	if err != nil || !ok {
		t.Fatalf("Visit: ok=%v err=%v", ok, err)
	}
	if vr.ID != v.ID || len(tracks) != 1 || len(tracks[0].Shots) != 2 {
		t.Fatalf("visit detail wrong: %+v, %d tracks", vr, len(tracks))
	}
	if tracks[0].Shots[0].Box != tr.Shots[0].Box || len(tracks[0].Candidates) != 1 {
		t.Fatalf("track detail wrong: %+v", tracks[0])
	}
	// The best picture is the shot taken at the Best shot's moment.
	if tracks[0].Shots[0].File != g.BestFile {
		t.Fatalf("best picture is %q, want the first shot %q", g.BestFile, tracks[0].Shots[0].File)
	}

	loose, err := s.LooseTracks(run, t0.Add(-time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(loose) != 1 || loose[0].ID != 2 || loose[0].Note != "ignored" {
		t.Fatalf("loose tracks wrong: %+v", loose)
	}
	c, err := s.Counts(run)
	if err != nil {
		t.Fatal(err)
	}
	if c != (Counts{Visits: 1, Tracks: 2, Loose: 1, Shots: 4}) {
		t.Fatalf("counts wrong: %+v", c)
	}
	first, last, ok, err := s.Span(run)
	if err != nil || !ok || !first.Equal(tr.Start) || !last.Equal(tr.Start) {
		t.Fatalf("span wrong: %v %v %v %v", first, last, ok, err)
	}
}

// When two open visits are joined, the one left without tracks goes away.
func TestJoinedVisitRemovesTheEmptyOne(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	run := NewRunID(t0, "live")
	if err := s.BeginRun(Run{ID: run, Started: t0, Mode: "live", Source: "feeder"}); err != nil {
		t.Fatal(err)
	}
	a := track(1, "feeder", t0, 5*time.Second, "sp", 0.9)
	b := track(2, "feeder", t0.Add(50*time.Second), 5*time.Second, "sp", 0.9)
	bridge := track(3, "feeder", t0.Add(3*time.Second), 49*time.Second, "sp", 0.9)
	for _, tr := range []core.Track{a, b} {
		if err := s.SaveTrack(run, tr, ""); err != nil {
			t.Fatal(err)
		}
	}
	va := core.Visit{ID: "A", Camera: "feeder", Species: "sp", P: 0.9, Start: a.Start, End: a.End, Count: 1, Tracks: []int64{1}, Best: a.Shots[0]}
	vb := core.Visit{ID: "B", Camera: "feeder", Species: "sp", P: 0.9, Start: b.Start, End: b.End, Count: 1, Tracks: []int64{2}, Best: b.Shots[0]}
	if err := s.SaveVisit(run, va, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVisit(run, vb, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTrack(run, bridge, ""); err != nil {
		t.Fatal(err)
	}
	va.Tracks, va.End, va.Count = []int64{1, 3, 2}, b.End, 2
	if err := s.SaveVisit(run, va, false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Visits(run, t0.Add(-time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "A" || got[0].Tracks != 3 || got[0].Count != 2 {
		t.Fatalf("after the join: %+v", got)
	}
}

// A closed visit is never removed by the clean-up, and runs do not mix.
func TestRunsAreSeparate(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for _, run := range []string{"r1", "r2"} {
		if err := s.BeginRun(Run{ID: run, Started: t0, Mode: "replay", Source: "x"}); err != nil {
			t.Fatal(err)
		}
		tr := track(1, "feeder", t0, 5*time.Second, "sp", 0.9)
		if err := s.SaveTrack(run, tr, ""); err != nil {
			t.Fatal(err)
		}
		v := core.Visit{ID: "same-id", Camera: "feeder", Species: "sp", P: 0.9, Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{1}, Best: tr.Shots[0]}
		if err := s.SaveVisit(run, v, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, run := range []string{"r1", "r2"} {
		got, err := s.Visits(run, t0.Add(-time.Hour), t0.Add(time.Hour))
		if err != nil || len(got) != 1 {
			t.Fatalf("run %s: %d visits, err %v", run, len(got), err)
		}
	}
	runs, err := s.Runs(10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs: %d, err %v", len(runs), err)
	}
	if err := s.EndRun("r1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	r, ok, err := s.RunByID("r1")
	if err != nil || !ok || r.Ended.IsZero() {
		t.Fatalf("run r1 not stamped as ended: %+v %v %v", r, ok, err)
	}
	if err := s.SavePerf("r1", "feeder", t0, map[string]float64{"fps": 5}); err != nil {
		t.Fatal(err)
	}
	p, err := s.LatestPerf("r1")
	if err != nil || len(p) != 1 || p[0].Camera != "feeder" {
		t.Fatalf("perf: %+v %v", p, err)
	}
}

func TestRegulars(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	live, replay := NewRunID(t0, "live"), NewRunID(t0, "replay")
	for _, r := range []Run{{ID: live, Started: t0, Mode: "live", Source: "feeder"}, {ID: replay, Started: t0, Mode: "replay", Source: "clip.mkv"}} {
		if err := s.BeginRun(r); err != nil {
			t.Fatal(err)
		}
	}
	save := func(run string, id int64, cam string, dur time.Duration, species string, p float64) {
		t.Helper()
		if err := s.SaveTrack(run, track(id, cam, t0.Add(time.Duration(id)*time.Minute), dur, species, p), ""); err != nil {
			t.Fatal(err)
		}
	}
	save(live, 1, "feeder", 5*time.Second, "clear", 0.9)
	save(live, 2, "feeder", 5*time.Second, "clear", 0.95)   // twice: listed once
	save(live, 3, "feeder", time.Second, "brief", 0.99)     // too brief
	save(live, 4, "feeder", 20*time.Second, "weak", 0.6)    // too doubtful
	save(live, 5, "feeder", 20*time.Second, "", 0)          // unnamed
	save(live, 6, "pond", 20*time.Second, "elsewhere", 0.9) // another camera
	save(replay, 7, "feeder", 20*time.Second, "replayed", 0.9)
	got, err := s.Regulars("feeder", 0.70, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "clear" {
		t.Errorf("regulars %q, want [clear]", got)
	}
}

func TestTheLastTrackNumberOfACameraInARun(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for _, run := range []string{"r1", "r2"} {
		if err := s.BeginRun(Run{ID: run, Started: t0, Mode: "live"}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.LastTrackID("r1", "feeder"); err != nil || n != 0 {
		t.Fatalf("with no tracks: %d, %v; want 0", n, err)
	}
	for _, c := range []struct {
		run, cam string
		id       int64
	}{{"r1", "feeder", 1}, {"r1", "feeder", 7}, {"r1", "yard", 12}, {"r2", "feeder", 30}} {
		if err := s.SaveTrack(c.run, track(c.id, c.cam, t0, time.Second, "", 0), ""); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.LastTrackID("r1", "feeder"); err != nil || n != 7 {
		t.Errorf("feeder in r1: %d, %v; want 7", n, err)
	}
	if n, _ := s.LastTrackID("r2", "feeder"); n != 30 {
		t.Errorf("feeder in r2: %d, want 30", n)
	}
}

func TestNamesThatLookAlikeAsFoldersStayApart(t *testing.T) {
	if FolderName("feeder-2_a") != "feeder-2_a" {
		t.Error("a plain name changed")
	}
	a, b := FolderName("Été"), FolderName("Àtà")
	if a == b || strings.ContainsAny(a, `/\. `) || FolderName("..") == ".." || FolderName("") == "" {
		t.Errorf("%q and %q", a, b)
	}
}
