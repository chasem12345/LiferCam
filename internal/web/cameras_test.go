package web

import (
	"strings"
	"testing"
	"time"

	"lifercam/internal/core"
)

// pondVisit adds a counted Blue Jay at a second camera.
func pondVisit(t *testing.T, f *fixture) {
	t.Helper()
	at := time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC)
	tr := core.Track{ID: 40, Camera: "pond", Start: at, End: at.Add(time.Second), Hits: 20, MaxScore: 0.9, Species: "jay", P: 0.9,
		Shots: []core.Shot{{Time: at, Quality: 1, Crop: testCrop()}}}
	if err := f.st.SaveTrack(f.r1, tr, ""); err != nil {
		t.Fatal(err)
	}
	v := core.Visit{ID: "p1", Camera: "pond", Species: "jay", P: 0.9, Start: tr.Start, End: tr.End, Count: 1, Tracks: []int64{40}, Best: tr.Shots[0]}
	if err := f.st.SaveVisit(f.r1, v, true); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetFeeder("jay", "yes"); err != nil {
		t.Fatal(err)
	}
}

func TestOneCameraHasNoCameraButtons(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/?day=2026-12-23", "/?day=2026-12-23&camera=feeder", "/?day=2026-12-23&camera=nowhere"} {
		if _, body := get(t, f.srv, p); strings.Contains(body, "All cameras") {
			t.Errorf("%s has buttons", p)
		}
	}
}

func TestTheCameraButtonsNarrowTheWholeDay(t *testing.T) {
	f := newFixture(t)
	pondVisit(t, f)
	if err := f.st.SetFeeder("card", "yes"); err != nil {
		t.Fatal(err)
	}
	_, body := get(t, f.srv, "/?day=2026-12-23")
	want(t, "all", body, `class="btn on" href="/?day=2026-12-23" aria-current="true">All cameras</a>`,
		`href="/?camera=feeder&amp;day=2026-12-23">feeder</a>`, `href="/?camera=pond&amp;day=2026-12-23">pond</a>`,
		`<span class="num">2</span><span class="lbl">Visits seen</span>`, `<span class="num">2</span><span class="lbl">Species</span>`, "Blue Jay", "Northern Cardinal")
	if strings.Contains(body, `name="camera"`) {
		t.Error("the camera is still chosen from a list too")
	}

	_, body = get(t, f.srv, "/?day=2026-12-23&camera=pond")
	want(t, "pond", body, `<span class="num">1</span><span class="lbl">Visits seen</span>`, `<span class="num">1</span><span class="lbl">Species</span>`, "0 not named", "Blue Jay",
		`href="/?camera=pond&amp;day=2026-12-22"`, `href="/?camera=pond&amp;day=2026-12-24"`,
		`camera=pond&amp;day=2026-12-23&amp;select=1`)
	if strings.Contains(body, "Northern Cardinal") || strings.Contains(body, "Showing ") {
		t.Error("the pond's day shows the feeder, or counts what it left out")
	}
	// The day's other filters stay when the camera changes, and the camera
	// stays when they are cleared.
	_, body = get(t, f.srv, "/?day=2026-12-23&camera=pond&species=jay")
	want(t, "filtered", body, "Showing 1 of 1 visit.", `name="camera" value="pond"`, `href="/?camera=pond&amp;day=2026-12-23">Show all</a>`,
		`href="/?camera=feeder&amp;day=2026-12-23&amp;species=jay">feeder</a>`)
}
