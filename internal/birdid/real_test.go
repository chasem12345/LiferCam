package birdid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"lifercam/internal/core"
)

// Tests that load the real models. They are skipped unless LIFERCAM_MODELS
// names the folder with yolox_s.onnx, bioclip2_vision_int8.onnx and the labels.
//
//	LIFERCAM_MODELS       the models folder
//	LIFERCAM_CONFIG       the folder with bird_names_v2026.json and species-us.json
//	LIFERCAM_TEST_PHOTOS  a folder of bird pictures (jpg, png or P6 ppm) named
//	                      bird-<species-name>.<ext>, read in place; the name
//	                      is the right answer
//	LIFERCAM_BIRDID_REF   LiferList's reference answers (reference-local.json
//	                      and its rgb/ and photos/ folders of ppm files)

func realModel(t *testing.T) *Model {
	t.Helper()
	dir := os.Getenv("LIFERCAM_MODELS")
	if dir == "" {
		t.Skip("LIFERCAM_MODELS is not set")
	}
	m, err := LoadModel(dir, DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func configFile(t *testing.T, name string) string {
	t.Helper()
	dir := os.Getenv("LIFERCAM_CONFIG")
	if dir == "" {
		t.Skip("LIFERCAM_CONFIG is not set")
	}
	return filepath.Join(dir, name)
}

// readPPM reads a binary 8-bit P6 file.
func readPPM(raw []byte) (*image.RGBA, error) {
	var w, h, maxv int
	if _, err := fmt.Sscanf(string(raw[:min(len(raw), 64)]), "P6\n%d %d\n%d", &w, &h, &maxv); err != nil || maxv != 255 {
		return nil, errors.New("not an 8-bit P6 file")
	}
	n := len(fmt.Sprintf("P6\n%d %d\n255\n", w, h))
	if len(raw) < n+w*h*3 {
		return nil, errors.New("cut short")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	px := raw[n:]
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = px[i*3], px[i*3+1], px[i*3+2], 255
	}
	return img, nil
}

// loadPicture decodes a jpg, png or ppm file into an RGBA picture.
func loadPicture(path string) (*image.RGBA, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(raw, []byte("P6")) {
		return readPPM(raw)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	return img, nil
}

// frameDet makes what a core.Frame carries for a picture: the finder picture
// as blue-green-red bytes, and its scale. It uses Letterbox, so the bytes are
// exactly the planes Detect feeds the finder.
func frameDet(img *image.RGBA) ([]byte, float64) {
	planes, r := Letterbox(img, nil)
	const plane = core.DetSize * core.DetSize
	det := make([]byte, 3*plane)
	for i := 0; i < plane; i++ {
		det[i*3], det[i*3+1], det[i*3+2] = byte(planes[i]), byte(planes[plane+i]), byte(planes[2*plane+i])
	}
	return det, r
}

func TestRealModelStamp(t *testing.T) {
	m := realModel(t)
	st := m.Stamp()
	t.Logf("stamp %s; load: labels %v, finder %v, namer %v", st, m.LoadLabels, m.LoadDetector, m.LoadEmbedder)
	if !strings.HasPrefix(st, m.Labels.Edition+"-"+m.Labels.Sha8+"-") || strings.Count(st, "@") != 2 {
		t.Fatalf("stamp %q", st)
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for i := range img.Pix {
		img.Pix[i] = 127
	}
	dets, best, err := m.Detect(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("grey picture: %d detections, best %v", len(dets), best)
	if len(dets) == 0 && best != -1 {
		t.Fatalf("best %v with no detections", best)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Classify(ctx, img, Box{0, 0, 100, 100}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled Classify gave %v", err)
	}
	if _, err := m.DetectDet(ctx, make([]byte, 3*core.DetSize*core.DetSize), 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled DetectDet gave %v", err)
	}
	if _, err := m.Classify(context.Background(), img, Box{0, 0, 100, 100}); err != nil {
		t.Fatalf("the model is not usable after a cancelled run: %v", err)
	}
	m.Close()
	m.Close()
	if _, err := m.DetectDet(context.Background(), make([]byte, 3*core.DetSize*core.DetSize), 1); err == nil {
		t.Error("a closed model ran the finder")
	}
}

func TestRealFindersRunSideBySideAndGiveTheSameAnswers(t *testing.T) {
	dir := os.Getenv("LIFERCAM_MODELS")
	if dir == "" {
		t.Skip("LIFERCAM_MODELS is not set")
	}
	m, err := LoadWith(dir, Options{Options: DefaultOptions(), FinderThreads: 2, MaxFinders: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if n := m.Finders(); n != 1 {
		t.Fatalf("%d finders loaded before any was needed", n)
	}
	m.MinScore = 0.01
	noise := make([]byte, 3*core.DetSize*core.DetSize)
	seed := uint32(12345)
	for i := range noise {
		seed = seed*1664525 + 1013904223
		noise[i] = byte(seed >> 24)
	}
	want, err := m.DetectDet(context.Background(), noise, 1)
	if err != nil {
		t.Fatal(err)
	}
	if n := m.Finders(); n != 1 {
		t.Fatalf("one run after another made %d finders", n)
	}
	// Eight callers at once, three finders: every answer is the same, and
	// no more than three copies are made.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 4 {
				got, err := m.DetectDet(context.Background(), noise, 1)
				if err != nil {
					errs <- err
					return
				}
				if !reflect.DeepEqual(got, want) {
					errs <- fmt.Errorf("a run beside others gave %d boxes, alone %d", len(got), len(want))
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := m.Finders(); n < 2 || n > 3 {
		t.Errorf("%d finders after eight callers at once, want 2 or 3", n)
	}
	m.Close()
	if _, err := m.DetectDet(context.Background(), noise, 1); err == nil {
		t.Error("a closed model ran")
	}
	m.Close() // twice is fine
}

func TestRealDetectDetGrey(t *testing.T) {
	m := realModel(t)
	det := bytes.Repeat([]byte{core.DetPad}, 3*core.DetSize*core.DetSize)
	dets, err := m.DetectDet(context.Background(), det, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("grey picture: %d birds", len(dets))
	if len(dets) != 0 {
		t.Errorf("a plain grey picture has %d birds: %v", len(dets), dets)
	}
	// MinScore is honoured: with the floor at 0.01 a noisy picture may give
	// boxes, and none is below the floor, best first.
	m.MinScore = 0.01
	noise := make([]byte, len(det))
	seed := uint32(12345)
	for i := range noise {
		seed = seed*1664525 + 1013904223
		noise[i] = byte(seed >> 24)
	}
	dets, err = m.DetectDet(context.Background(), noise, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("noise picture at floor 0.01: %d boxes", len(dets))
	for i, d := range dets {
		if d.Score < 0.01 || (i > 0 && dets[i-1].Score < d.Score) {
			t.Fatalf("box %d: %+v after %+v", i, d, dets[:i])
		}
	}
}

// photos returns the bird pictures of LIFERCAM_TEST_PHOTOS, or skips.
func photos(t *testing.T) []string {
	t.Helper()
	dir := os.Getenv("LIFERCAM_TEST_PHOTOS")
	if dir == "" {
		t.Skip("LIFERCAM_TEST_PHOTOS is not set")
	}
	var out []string
	for _, ext := range []string{"jpg", "jpeg", "png", "ppm"} {
		m, _ := filepath.Glob(filepath.Join(dir, "bird-*."+ext))
		out = append(out, m...)
	}
	sort.Strings(out)
	if len(out) == 0 {
		t.Skip("no bird-*.jpg/png/ppm in LIFERCAM_TEST_PHOTOS")
	}
	return out
}

// slug lowercases a name and keeps letters and digits, so "Great Gray Owl" and
// "great-grey-owl" meet.
func slug(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "gray", "grey")
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cropOf is the square crop the program cuts around a box, at the picture's
// own resolution.
func cropOf(img *image.RGBA, box Box) *image.RGBA {
	b := img.Bounds()
	return CutSquare(img, SquareCropRect(box, b.Dx(), b.Dy()))
}

func TestRealBirdPhotos(t *testing.T) {
	m := realModel(t)
	names, err := ReadNames(configFile(t, "bird_names_v2026.json"))
	if err != nil {
		t.Fatal(err)
	}
	list, err := ReadSpeciesList(configFile(t, "species-us.json"))
	if err != nil {
		t.Fatal(err)
	}
	allowed, unknown := m.Labels.Allow(list)
	t.Logf("US list: %d ids, %d allowed, %d not in the labels", len(list), allowed.Len(), unknown)
	ctx := context.Background()
	files := photos(t)
	hits, hitsAll := 0, 0
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		want := slug(strings.TrimPrefix(base, "bird-"))
		img, err := loadPicture(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		b := img.Bounds()
		dets, best, err := m.Detect(ctx, img)
		if err != nil {
			t.Fatal(err)
		}
		pick, ok := PickBox(dets, b.Dx(), b.Dy(), BoxMin)
		if !ok {
			t.Errorf("%s: no bird found (best score %v)", base, best)
			continue
		}

		// The finder fed from frame bytes gives the boxes Detect gives.
		det, scale := frameDet(img)
		cdets, err := m.DetectDet(ctx, det, scale)
		if err != nil {
			t.Fatal(err)
		}
		cpick, ok := PickBox(cdets, b.Dx(), b.Dy(), BoxMin)
		if !ok || core.IoU(cpick.Box, pick.Box) < 0.999 || math.Abs(cpick.Score-pick.Score) > 1e-9 {
			t.Errorf("%s: DetectDet picked %+v, Detect %+v", base, cpick, pick)
		}
		for i := 1; i < len(cdets); i++ {
			if cdets[i-1].Score < cdets[i].Score {
				t.Errorf("%s: DetectDet not best first", base)
			}
		}

		crop := cropOf(img, pick.Box)
		res, err := m.NameCrops(ctx, []*image.RGBA{crop}, allowed, 5)
		if err != nil {
			t.Fatal(err)
		}
		all, err := m.NameCrops(ctx, []*image.RGBA{crop}, nil, 5)
		if err != nil {
			t.Fatal(err)
		}
		// With no filter a single crop gives what Classify gives.
		cls, err := m.Classify(ctx, img, pick.Box)
		if err != nil {
			t.Fatal(err)
		}
		if cls[0].ID != all.Candidates[0].ID || math.Abs(cls[0].P-all.Candidates[0].P) > 0.005 {
			t.Errorf("%s: Classify %v, NameCrops %v", base, cls[0], all.Candidates[0])
		}
		// Allowed candidates are all on the list, probabilities sum to <= 1.
		in := map[string]bool{}
		for _, id := range list {
			in[id] = true
		}
		sum := 0.0
		for _, c := range res.Candidates {
			if !in[c.ID] {
				t.Errorf("%s: %s is not on the list", base, c.ID)
			}
			sum += c.P
		}
		if sum > 1.0005 {
			t.Errorf("%s: top 5 sum %v", base, sum)
		}
		if len(res.PerCrop) != 1 || res.PerCrop[0].ID != res.Candidates[0].ID {
			t.Errorf("%s: per-crop %v vs %v", base, res.PerCrop, res.Candidates)
		}
		if n := l2(res.Embedding); math.Abs(n-1) > 1e-5 {
			t.Errorf("%s: embedding length %v", base, n)
		}
		got := slug(names.Common(res.Candidates[0].ID))
		gotAll := slug(names.Common(all.Candidates[0].ID))
		matches := func(got string) bool { return got == want || (got != "" && strings.HasSuffix(want, got)) } // "Redpoll" is the file's "common redpoll"
		miss := ""
		if !matches(got) {
			miss = "  MISS"
		}
		if matches(got) {
			hits++
		}
		if matches(gotAll) {
			hitsAll++
		}
		t.Logf("%-42s box score %.3f; US list: %s %.3f (all species: %s %.3f); finder-from-bytes score %.3f%s", base, pick.Score,
			names.Common(res.Candidates[0].ID), res.Candidates[0].P, names.Common(all.Candidates[0].ID), all.Candidates[0].P, cpick.Score, miss)
	}
	t.Logf("right species first: %d of %d with the US list, %d of %d with every species", hits, len(files), hitsAll, len(files))
	if hits < len(files)*3/4 {
		t.Errorf("only %d of %d named right with the US list", hits, len(files))
	}
}

func l2(v []float32) float64 {
	s := 0.0
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	return math.Sqrt(s)
}

// Several crops of one bird: the mean names it, and a second look from a
// different cut does not change the answer.
func TestRealNameSeveralCrops(t *testing.T) {
	m := realModel(t)
	list, err := ReadSpeciesList(configFile(t, "species-us.json"))
	if err != nil {
		t.Fatal(err)
	}
	allowed, _ := m.Labels.Allow(list)
	files := photos(t)
	img, err := loadPicture(files[0])
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	dets, _, err := m.Detect(context.Background(), img)
	if err != nil {
		t.Fatal(err)
	}
	pick, ok := PickBox(dets, b.Dx(), b.Dy(), BoxMin)
	if !ok {
		t.Fatal("no bird")
	}
	shift := func(dx, dy float64) *image.RGBA {
		bx := Box{pick.Box[0] + dx, pick.Box[1] + dy, pick.Box[2] + dx, pick.Box[3] + dy}
		return cropOf(img, bx)
	}
	crops := []*image.RGBA{shift(0, 0), shift(6, 4), shift(-5, 3)}
	res, err := m.NameCrops(context.Background(), crops, allowed, 3)
	if err != nil {
		t.Fatal(err)
	}
	one, err := m.NameCrops(context.Background(), crops[:1], allowed, 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: three crops %v, per crop %v, took %v; one crop %v", filepath.Base(files[0]), res.Candidates, res.PerCrop, res.Took, one.Candidates)
	if len(res.PerCrop) != 3 || len(res.Candidates) != 3 || res.Took <= 0 {
		t.Fatalf("%+v", res)
	}
	if res.Candidates[0].ID != one.Candidates[0].ID {
		t.Errorf("three crops name %s, one crop %s", res.Candidates[0].ID, one.Candidates[0].ID)
	}
	for i := 1; i < len(res.Candidates); i++ {
		if res.Candidates[i-1].P < res.Candidates[i].P {
			t.Errorf("candidates not best first: %v", res.Candidates)
		}
	}
}

// ---- LiferList's reference answers ----

type refOut struct {
	Width, Height int
	Status        string
	BirdScore     *float64
	Box           []float64
	Embedding     []float64
	Top           []struct {
		S string
		P float64
	}
}

type refFile struct {
	Fixtures map[string]refOut
	Photos   map[string]refOut
}

func boxIoU(a, b []float64) float64 {
	iw := math.Max(0, math.Min(a[2], b[2])-math.Max(a[0], b[0]))
	ih := math.Max(0, math.Min(a[3], b[3])-math.Max(a[1], b[1]))
	inter := iw * ih
	return inter / ((a[2]-a[0])*(a[3]-a[1]) + (b[2]-b[0])*(b[3]-b[1]) - inter + 1e-9)
}

type parityRow struct {
	name                       string
	refStatus, ourStatus       string
	iou, dp, cos               float64
	refTop, ourTop             string
	refP, ourP, gap            float64
	topSame, gapOK, hasBox, ok bool
}

// compareSet runs every picture of a reference through Detect, PickBox and
// Classify (the whole-photo path) and returns the rows.
func compareSet(t *testing.T, m *Model, ref map[string]refOut, load func(name string) (*image.RGBA, error)) []parityRow {
	names := make([]string, 0, len(ref))
	for k := range ref {
		names = append(names, k)
	}
	sort.Strings(names)
	var rows []parityRow
	for _, name := range names {
		rf := ref[name]
		img, err := load(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b := img.Bounds()
		row := parityRow{name: name, refStatus: rf.Status, ourStatus: "no_bird"}
		dets, _, err := m.Detect(context.Background(), img)
		if err != nil {
			t.Fatal(err)
		}
		pick, found := PickBox(dets, b.Dx(), b.Dy(), BoxMin)
		var cands []Candidate
		if found {
			if cands, err = m.Classify(context.Background(), img, pick.Box); err != nil {
				t.Fatal(err)
			}
			if len(cands) > 0 {
				row.ourStatus = "ok"
			}
		}
		if rf.Status == "ok" && row.ourStatus == "ok" {
			row.hasBox = true
			row.iou = boxIoU(rf.Box, pick.Box[:])
			row.refTop, row.refP = rf.Top[0].S, rf.Top[0].P
			row.ourTop, row.ourP = cands[0].ID, cands[0].P
			row.gap = row.refP
			if len(rf.Top) > 1 {
				row.gap = row.refP - rf.Top[1].P
			}
			row.topSame = row.ourTop == row.refTop
			row.gapOK = row.gap < 0.02
			for _, c := range cands {
				if c.ID == row.refTop {
					row.dp = math.Abs(c.P - row.refP)
				}
			}
			if row.dp == 0 && !row.topSame {
				row.dp = row.refP
			}
			if len(rf.Embedding) == EmbedDim {
				emb, err := m.Embed(context.Background(), img, pick.Box)
				if err != nil {
					t.Fatal(err)
				}
				for k, x := range emb {
					row.cos += float64(x) * rf.Embedding[k]
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func summarise(t *testing.T, title string, rows []parityRow, listAll bool) (decisions, birds, topSame, topOK, iouOK int, maxDp, minCos float64) {
	minCos = 1
	for _, r := range rows {
		if r.refStatus == r.ourStatus {
			decisions++
		} else {
			t.Errorf("%s %s: decision differs: reference %s, ours %s", title, r.name, r.refStatus, r.ourStatus)
		}
		if !r.hasBox {
			continue
		}
		birds++
		if r.topSame {
			topSame++
		}
		if r.topSame || r.gapOK {
			topOK++
		}
		if r.iou >= 0.9 {
			iouOK++
		} else {
			t.Errorf("%s %s: box IoU %.3f < 0.9", title, r.name, r.iou)
		}
		maxDp = math.Max(maxDp, r.dp)
		if r.cos != 0 {
			minCos = math.Min(minCos, r.cos)
		}
		if listAll || !r.topSame {
			mark := ""
			if !r.topSame {
				mark = fmt.Sprintf("  MISS (reference top-1 p %.4f, top-two gap %.4f)", r.refP, r.gap)
			}
			t.Logf("  %-42s IoU %.3f  cos %.5f  ref %s %.4f  ours %s %.4f  |dp| %.4f%s", r.name, r.iou, r.cos, r.refTop, r.refP, r.ourTop, r.ourP, r.dp, mark)
		}
	}
	t.Logf("%s: decision %d/%d; with a bird %d: top-1 same %d, same or ref gap < 0.02: %d; IoU >= 0.9: %d; largest |p diff| of the reference's top-1 %.4f; smallest embedding cosine %.5f",
		title, decisions, len(rows), birds, topSame, topOK, iouOK, maxDp, minCos)
	return
}

// TestRealModelsAgainstReference runs LiferList's own results through Detect,
// PickBox and Classify. The reference's pictures are ppm files (the decoded
// pixels LiferList's code saw), so the pixels going in are identical and no
// decoder difference needs a tolerance; the tolerance is LiferCull's: the same
// bird / no-bird decision, box IoU at least 0.9, the same top-1 species (or a
// reference top-two gap under 0.02) on every fixture, and the same top-1 on at
// least 52 of the 60 photos.
func TestRealModelsAgainstReference(t *testing.T) {
	m := realModel(t)
	refDir := os.Getenv("LIFERCAM_BIRDID_REF")
	if refDir == "" {
		t.Skip("LIFERCAM_BIRDID_REF is not set")
	}
	raw, err := os.ReadFile(filepath.Join(refDir, "reference-local.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ref refFile
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Fixtures) != 18 || len(ref.Photos) != 60 {
		t.Fatalf("reference has %d fixtures and %d photos, expected 18 and 60", len(ref.Fixtures), len(ref.Photos))
	}
	t.Run("fixtures", func(t *testing.T) {
		rows := compareSet(t, m, ref.Fixtures, func(name string) (*image.RGBA, error) {
			return loadPicture(filepath.Join(refDir, "rgb", strings.TrimSuffix(name, ".webp")+".ppm"))
		})
		dec, birds, _, topOK, iouOK, _, _ := summarise(t, "18 fixtures", rows, true)
		if dec != 18 {
			t.Errorf("bird / no-bird decision equals the reference for %d of 18", dec)
		}
		if topOK != birds || iouOK != birds {
			t.Errorf("fixtures: top-1 (or reference gap < 0.02) %d/%d, IoU %d/%d", topOK, birds, iouOK, birds)
		}
	})
	t.Run("photos", func(t *testing.T) {
		rows := compareSet(t, m, ref.Photos, func(name string) (*image.RGBA, error) {
			return loadPicture(filepath.Join(refDir, "photos", name+".ppm"))
		})
		dec, birds, topSame, _, iouOK, _, _ := summarise(t, "60 photos", rows, false)
		if dec != 60 {
			t.Errorf("decision equals the reference for %d of 60", dec)
		}
		if iouOK != birds {
			t.Errorf("IoU >= 0.9 for %d of %d", iouOK, birds)
		}
		if topSame < 52 {
			t.Errorf("top-1 same on %d of %d photos with a bird, want at least 52", topSame, birds)
		}
	})
}
