package hires

import (
	"context"
	"image"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/core"
)

func TestShrinkAveragesBlocks(t *testing.T) {
	// 4x2 picture: left half white, right half black.
	rgb := make([]byte, 4*2*3)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			i := (y*4 + x) * 3
			rgb[i], rgb[i+1], rgb[i+2] = 255, 255, 255
		}
	}
	got := shrink(rgb, 4, 2, 2, 1)
	if len(got) != 2 || got[0] != 255 || got[1] != 0 {
		t.Fatalf("shrink gave %v, want [255 0]", got)
	}
	if got := shrink(rgb[:5], 4, 2, 2, 1); len(got) != 2 || got[0] != 0 {
		t.Fatalf("a picture with too few bytes must give a blank answer, got %v", got)
	}
}

func TestTinySizeKeepsTheShape(t *testing.T) {
	if w, h := tinySize(640, 360); w != 96 || h != 54 {
		t.Fatalf("640x360 gave %dx%d, want 96x54", w, h)
	}
	if w, h := tinySize(640, 480); w != 96 || h != 72 {
		t.Fatalf("640x480 gave %dx%d, want 96x72", w, h)
	}
}

// scene is a tiny picture with two squares whose places depend on the frame
// number, each moving at its own pace, so no two frames within a few hundred
// look alike.
func scene(frame int) []byte {
	const w, h = 96, 54
	px := make([]byte, w*h)
	for i := range px {
		px[i] = 60
	}
	square := func(x, y int) {
		for dy := 0; dy < 8; dy++ {
			for dx := 0; dx < 8; dx++ {
				px[((y+dy)%h)*w+(x+dx)%w] = 230
			}
		}
	}
	square(frame*2, 10)
	square(40, frame)
	return px
}

func TestGapOfFindsTheGap(t *testing.T) {
	const fps = 25.0
	better := make([][]byte, 400) // 16 s
	for j := range better {
		better[j] = scene(j)
	}
	for _, frames := range []int{12, -20, 0} { // the better stream runs 0.48 s late, 0.8 s early, level
		var watch []tiny
		for i := 0; i < 50; i++ { // 10 s at 5 a second, from second 3
			at := 3 + float64(i)/5
			watch = append(watch, tiny{at: at, px: scene(int(math.Round(at*fps)) + frames)})
		}
		gap, matched, spread := gapOf(watch, timed(better, 0, fps), 2.5)
		want := float64(frames) / fps
		if math.Abs(gap-want) > 0.001 || matched != 49 || spread > 0.001 {
			t.Errorf("gap %+.3f (matched %d, spread %.3f), want %+.3f from 49 pictures", gap, matched, spread, want)
		}
	}
}

func TestGapOfForgivesABrighterStream(t *testing.T) {
	const fps = 25.0
	better := make([][]byte, 300)
	for j := range better {
		better[j] = scene(j)
		for i := range better[j] {
			better[j][i] += 14 // the other stream is a little brighter
		}
	}
	var watch []tiny
	for i := 0; i < 30; i++ {
		at := 3 + float64(i)/5
		watch = append(watch, tiny{at: at, px: scene(int(math.Round(at*fps)) + 5)})
	}
	gap, matched, _ := gapOf(watch, timed(better, 0, fps), 2.5)
	if math.Abs(gap-0.2) > 0.001 || matched != 29 {
		t.Fatalf("gap %+.3f from %d pictures, want +0.200 from 29", gap, matched)
	}
}

func TestGapOfNeedsMovement(t *testing.T) {
	better := make([][]byte, 300)
	for j := range better {
		better[j] = scene(0)
	}
	var watch []tiny
	for i := 0; i < 30; i++ {
		watch = append(watch, tiny{at: 3 + float64(i)/5, px: scene(0)})
	}
	if _, matched, _ := gapOf(watch, timed(better, 0, 25), 2.5); matched != 0 {
		t.Fatalf("a still scene matched %d pictures; it can say nothing about the gap", matched)
	}
	if n := movedCount(watch); n != 0 {
		t.Fatalf("movedCount of a still scene is %d", n)
	}
}

func TestGapOfSkipsPicturesWhoseWindowIsCutOff(t *testing.T) {
	const fps = 25.0
	better := make([][]byte, 200) // seconds 0 to 8
	for j := range better {
		better[j] = scene(j)
	}
	var watch []tiny
	for i := 0; i < 40; i++ { // seconds 0 to 8: the first and last 2.5 s have no full window
		at := float64(i) / 5
		watch = append(watch, tiny{at: at, px: scene(int(math.Round(at * fps)))})
	}
	gap, matched, _ := gapOf(watch, timed(better, 0, fps), 2.5)
	if matched == 0 || matched > 16 || math.Abs(gap) > 0.001 {
		t.Fatalf("gap %+.3f from %d pictures; want 0 from the 15 or so in the middle", gap, matched)
	}
}

func TestRegion(t *testing.T) {
	cases := []struct {
		name string
		box  core.Box
		side int
	}{
		{"small bird gets the smallest region", core.Box{1000, 500, 1060, 560}, 480},
		{"large bird gets four times its longer side", core.Box{1000, 500, 1400, 700}, 1600},
		{"never more than the picture", core.Box{100, 100, 2100, 1100}, 2160},
		{"in a corner", core.Box{3800, 2100, 3840, 2160}, 480},
		{"at the top left", core.Box{0, 0, 30, 30}, 480},
	}
	for _, c := range cases {
		r := region(c.box, 3840, 2160, regionTimes)
		if r.Dx() != c.side || r.Dy() != c.side {
			t.Errorf("%s: region %v, want side %d", c.name, r, c.side)
		}
		if r.Min.X < 0 || r.Min.Y < 0 || r.Max.X > 3840 || r.Max.Y > 2160 {
			t.Errorf("%s: region %v leaves the picture", c.name, r)
		}
		if r.Min.X%2 != 0 || r.Min.Y%2 != 0 || r.Dx()%2 != 0 {
			t.Errorf("%s: region %v has an odd edge", c.name, r)
		}
		cx, cy := c.box.Centre()
		if c.side < 2160 && !(image.Pt(int(cx), int(cy)).In(r)) {
			t.Errorf("%s: region %v does not hold the bird's middle", c.name, r)
		}
	}
	if r := region(core.Box{10, 10, 40, 40}, 320, 240, regionTimes); r.Dx() != 240 || r.Dy() != 240 {
		t.Errorf("a picture smaller than the smallest region: got %v, want side 240", r)
	}
}

// need skips the test when ffmpeg or ffprobe is not installed.
func need(t *testing.T) {
	t.Helper()
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed: skipping the tests that need it", p)
		}
	}
}

// largeClip is 8 seconds of 1280x720 with a white square crossing a dark
// picture left to right and a second one going down: a scene in which every
// moment looks different.
func largeClip(t *testing.T) string {
	t.Helper()
	need(t)
	path := filepath.Join(t.TempDir(), "large.mkv")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "color=c=0x303030:size=1280x720:rate=25",
		"-f", "lavfi", "-i", "color=c=white:size=120x120:rate=25",
		"-f", "lavfi", "-i", "color=c=0xc0c0c0:size=90x90:rate=25",
		"-filter_complex", "[0][1]overlay=x='40+t*140':y=200[a];[a][2]overlay=x=600:y='20+t*70'",
		"-t", "8", "-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-pix_fmt", "yuv420p", path).CombinedOutput()
	if err != nil {
		t.Fatalf("could not make the test clip: %v: %s", err, out)
	}
	return path
}

// watchFrames decodes the clip as the small stream would show it (320x180, 5
// frames a second) starting `late` seconds into it, and stamps frame i as
// start + i/5: so the large recording runs `late` seconds ahead of the watched
// clock.
func watchFrames(t *testing.T, path string, late float64, start time.Time) []*core.Frame {
	t.Helper()
	// Every frame is decoded and each fifth one kept, so the kept frames'
	// moments are exact. (ffmpeg's fps filter, going from 25 to 5 a second,
	// hands out a frame 0.08 s newer than the moment it stamps on it.)
	raw, err := exec.Command("ffmpeg", "-v", "error", "-ss", secs(late), "-i", path, "-vf", "scale=320:180:flags=area",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1").Output()
	if err != nil {
		t.Fatalf("could not decode the test clip: %v", err)
	}
	const n = 320 * 180 * 3
	var out []*core.Frame
	for i := 0; (5*i+1)*n <= len(raw); i++ {
		out = append(out, &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / 5), W: 320, H: 180, RGB: raw[5*i*n : (5*i+1)*n]})
	}
	return out
}

// fixedFinder finds one bird, always at the same place in the picture it is
// shown, and remembers the pictures.
type fixedFinder struct {
	box  core.Box
	seen []image.Rectangle
}

func (f *fixedFinder) FindIn(_ context.Context, img *image.RGBA) ([]core.Detection, error) {
	f.seen = append(f.seen, img.Bounds())
	return []core.Detection{{Box: f.box, Score: 0.77}}, nil
}

func TestSizeReadsARecording(t *testing.T) {
	path := largeClip(t)
	w, h, s, err := size(context.Background(), "ffprobe", path)
	if err != nil || w != 1280 || h != 720 || math.Abs(s-8) > 0.2 {
		t.Fatalf("size gave %dx%d, %.2f s, %v; want 1280x720, 8 s", w, h, s, err)
	}
	if _, _, _, err := size(context.Background(), "ffprobe", filepath.Join(t.TempDir(), "none.mkv")); err == nil {
		t.Fatal("a missing file must be an error")
	}
}

func TestPullTakesTheFrameAtThatMoment(t *testing.T) {
	path := largeClip(t)
	ctx := context.Background()
	// The first square is at x = 40 + 140 t, y 200 to 320. At 2 s it covers
	// x 320 to 440; at 5 s x 740 to 860.
	r := image.Rect(300, 180, 500, 340)
	at2, err := pull(ctx, "ffmpeg", path, 2, r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if at2.Bounds().Dx() != 200 || at2.Bounds().Dy() != 160 {
		t.Fatalf("the pulled picture is %v, want 200x160", at2.Bounds())
	}
	if c := at2.RGBAAt(80, 80); c.R < 200 { // camera x 380, y 260: inside the square at 2 s
		t.Errorf("at 2 s the square should be in the region: middle pixel is %v", c)
	}
	at5, err := pull(ctx, "ffmpeg", path, 5, r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c := at5.RGBAAt(80, 80); c.R > 100 {
		t.Errorf("at 5 s the square has left the region: middle pixel is %v", c)
	}
	if _, err := pull(ctx, "ffmpeg", path, 60, r, 1); err == nil {
		t.Error("a moment past the end of the recording must be an error")
	}
}

func TestFilesTakeABirdsPictureFromTheLargeRecording(t *testing.T) {
	path := largeClip(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	const late = 0.6
	finder := &fixedFinder{}
	f, err := NewFiles(ctx, []Recording{{Path: path, Start: start}}, Options{Finder: finder})
	if err != nil {
		t.Fatal(err)
	}
	frames := watchFrames(t, path, late, start)
	if len(frames) < 30 {
		t.Fatalf("only %d watched frames were decoded", len(frames))
	}
	for _, fr := range frames {
		f.Watch(fr)
	}

	// A bird seen on the small stream 3 s in: the large recording's second 3.6,
	// when the first square covers x 544 to 664, y 200 to 320 (136 to 166 and
	// 50 to 80 on the small stream).
	shotAt := start.Add(3 * time.Second)
	small := image.NewRGBA(image.Rect(0, 0, 40, 40))
	tr := core.Track{ID: 1, Start: start.Add(2 * time.Second), End: start.Add(6 * time.Second),
		Shots: []core.Shot{{Time: shotAt, Box: core.Box{136, 50, 166, 80}, FrameW: 320, FrameH: 180, Score: 0.5, Crop: small}}}
	// The region is 480 wide around the square's middle (604, 260): it starts
	// at 364, 20, so the square sits at 180 to 300 in both directions. The
	// finder reports it a little tighter than the small stream had it.
	finder.box = core.Box{184, 182, 298, 300}
	if n := f.Improve(ctx, &tr); n != 1 {
		t.Fatalf("Improve swapped %d pictures, want 1 (stats %+v)", n, f.Stats())
	}
	if gap := f.pieces[0].gap; math.Abs(gap-late) > 0.06 {
		t.Errorf("the measured gap is %+.2f s, want %+.2f", gap, late)
	}
	s := tr.Shots[0]
	if s.FrameW != 1280 || s.FrameH != 720 {
		t.Errorf("the shot's frame is %dx%d, want 1280x720", s.FrameW, s.FrameH)
	}
	want := core.Box{364 + 184, 20 + 182, 364 + 298, 20 + 300}
	if s.Box != want {
		t.Errorf("the shot's box is %v, want the finder's box in the large picture %v", s.Box, want)
	}
	if s.Score != 0.77 {
		t.Errorf("the shot's score is %v, want the finder's 0.77", s.Score)
	}
	if s.Crop == small || s.Crop == nil {
		t.Fatal("the shot kept its small picture")
	}
	if side := s.Crop.Bounds().Dx(); side < 140 || side > 150 { // 118 x 1.25
		t.Errorf("the new picture is %d wide, want about 147", side)
	}
	if c := s.Crop.RGBAAt(s.Crop.Bounds().Dx()/2, s.Crop.Bounds().Dy()/2); c.R < 200 {
		t.Errorf("the middle of the new picture should be the white square, got %v", c)
	}
	if len(finder.seen) != 1 || finder.seen[0].Dx() != 480 {
		t.Errorf("the finder was shown %v, want one 480 wide region", finder.seen)
	}
	st := f.Stats()
	if st.Better != 1 || st.Refound != 1 || st.Missed != 0 || st.Gaps != 1 {
		t.Errorf("stats %+v, want 1 better, 1 refound, 0 missed, 1 gap", st)
	}
	if f.pieces[0].watch != nil {
		t.Error("the tiny pictures are still held after the gap is known")
	}
}

func TestFilesTrustThePlaceWhenTheFinderSeesNoBirdThere(t *testing.T) {
	path := largeClip(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	finder := &fixedFinder{box: core.Box{0, 0, 30, 30}} // far from where the bird is
	f, err := NewFiles(ctx, []Recording{{Path: path, Start: start}}, Options{Finder: finder})
	if err != nil {
		t.Fatal(err)
	}
	for _, fr := range watchFrames(t, path, 0, start) {
		f.Watch(fr)
	}
	tr := core.Track{ID: 1, Start: start.Add(2 * time.Second), End: start.Add(6 * time.Second),
		Shots: []core.Shot{{Time: start.Add(3 * time.Second), Box: core.Box{115, 50, 145, 80}, FrameW: 320, FrameH: 180, Score: 0.5}}}
	if n := f.Improve(ctx, &tr); n != 1 {
		t.Fatalf("Improve swapped %d pictures, want 1", n)
	}
	s := tr.Shots[0]
	if want := (core.Box{460, 200, 580, 320}); s.Box != want {
		t.Errorf("the box is %v, want the small stream's box scaled up, %v", s.Box, want)
	}
	if s.Score != 0.5 {
		t.Errorf("the score changed to %v though the bird was not found again", s.Score)
	}
	if s.Second != core.SecondNoBird {
		t.Errorf("the second look says %v, want \"no bird there\"", s.Second)
	}
	if st := f.Stats(); st.Refound != 0 || st.Better != 1 {
		t.Errorf("stats %+v, want 1 better and none refound", st)
	}
}

func TestFilesLeaveAPictureTheyCannotBetter(t *testing.T) {
	path := largeClip(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	f, err := NewFiles(ctx, []Recording{{Path: path, Start: start}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	small := image.NewRGBA(image.Rect(0, 0, 40, 40))
	shot := core.Shot{Time: start.Add(3 * time.Second), Box: core.Box{115, 50, 145, 80}, FrameW: 320, FrameH: 180, Crop: small}

	// Nothing was watched: the streams cannot be lined up.
	tr := core.Track{End: start.Add(6 * time.Second), Shots: []core.Shot{shot}}
	if n := f.Improve(ctx, &tr); n != 0 || tr.Shots[0].Crop != small || tr.Shots[0].FrameW != 320 {
		t.Fatalf("with nothing watched Improve swapped %d and left %+v", n, tr.Shots[0].Box)
	}
	// A moment before the first recording.
	early := shot
	early.Time = start.Add(-time.Minute)
	tr = core.Track{End: start, Shots: []core.Shot{early}}
	if n := f.Improve(ctx, &tr); n != 0 {
		t.Fatalf("a moment before the first recording was swapped")
	}
	// Lined up, but the moment is past the recording's end.
	for _, fr := range watchFrames(t, path, 0, start) {
		f.Watch(fr)
	}
	tr = core.Track{End: start.Add(6 * time.Second), Shots: []core.Shot{shot}}
	if n := f.Improve(ctx, &tr); n != 1 {
		t.Fatalf("once lined up the picture should be swapped, got %d", n)
	}
	late := shot
	late.Time = start.Add(20 * time.Second)
	tr = core.Track{End: start.Add(21 * time.Second), Shots: []core.Shot{late}}
	if n := f.Improve(ctx, &tr); n != 0 || tr.Shots[0].Crop != small {
		t.Fatalf("a moment past the recording's end was swapped")
	}
	if st := f.Stats(); st.Missed != 3 || st.Better != 1 {
		t.Errorf("stats %+v, want 3 missed and 1 better", st)
	}
}

func TestNewFilesPutsRecordingsInOrder(t *testing.T) {
	path := largeClip(t)
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	f, err := NewFiles(context.Background(), []Recording{{Path: path, Start: start.Add(10 * time.Minute)}, {Path: path, Start: start}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p := f.pieceAt(start.Add(time.Minute)); p == nil || !p.Start.Equal(start) {
		t.Errorf("a time in the first recording found %+v", p)
	}
	if p := f.pieceAt(start.Add(11 * time.Minute)); p == nil || !p.Start.Equal(start.Add(10*time.Minute)) {
		t.Errorf("a time in the second recording found %+v", p)
	}
	if p := f.pieceAt(start.Add(-time.Second)); p != nil {
		t.Errorf("a time before every recording found %+v", p)
	}
	if _, err := NewFiles(context.Background(), nil, Options{}); err == nil {
		t.Error("no recordings must be an error")
	}
}

func TestChoose(t *testing.T) {
	expected := core.Box{100, 100, 300, 300} // where the small stream had the bird
	det := func(x0, y0, x1, y1, score float64) core.Detection {
		return core.Detection{Box: core.Box{x0, y0, x1, y1}, Score: score}
	}
	cases := []struct {
		name string
		dets []core.Detection
		want int
	}{
		{"nothing found", nil, -1},
		{"the bird, found again", []core.Detection{det(110, 105, 290, 310, 0.8)}, 0},
		{"the better overlap wins", []core.Detection{det(150, 150, 400, 400, 0.9), det(105, 100, 300, 295, 0.6)}, 1},
		{"a weak find at the same place is still the bird", []core.Detection{det(110, 105, 290, 310, 0.12)}, 0},
		{"something far away is not the bird", []core.Detection{det(500, 500, 600, 600, 0.9)}, -1},
		// The small stream boxed a feeder with a bird on it.
		{"a clear bird inside a weakly found feeder", []core.Detection{det(100, 100, 300, 300, 0.15), det(120, 200, 180, 260, 0.8)}, 1},
		{"a clear bird inside, the feeder not found at all", []core.Detection{det(120, 200, 180, 260, 0.8)}, 0},
		{"of two birds inside, the clearer", []core.Detection{det(120, 200, 180, 260, 0.6), det(220, 120, 280, 180, 0.9)}, 1},
		{"a faint thing inside is not taken", []core.Detection{det(120, 200, 180, 260, 0.3)}, -1},
		{"a faint thing inside does not replace a weak find", []core.Detection{det(100, 100, 300, 300, 0.15), det(120, 200, 180, 260, 0.4)}, 0},
		{"a clear bird found again is kept, whoever sits inside its box", []core.Detection{det(105, 100, 300, 295, 0.7), det(120, 200, 180, 260, 0.95)}, 0},
		{"a bird whose centre is outside is not taken", []core.Detection{det(280, 280, 420, 420, 0.9)}, -1},
	}
	for _, c := range cases {
		if got := choose(c.dets, expected); got != c.want {
			t.Errorf("%s: chose %d, want %d", c.name, got, c.want)
		}
	}
}
