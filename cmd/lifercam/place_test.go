package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/config"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func testIDs() []string {
	var ids []string
	for i := 0; i < 60; i++ {
		ids = append(ids, fmt.Sprintf("sp%02d", i))
	}
	return ids
}

// answer is a region-counts answer for Oklahoma in which only `common` has
// records in the state's month table, so the month in use can be told from the
// place. sp01 has never been recorded in the state.
func answer(t *testing.T, dir string, month int, common string) string {
	t.Helper()
	tbl := func(area string, m int, rec map[string]float64) map[string]any {
		return map[string]any{"area": area, "month": m, "n": 1000, "records": rec}
	}
	doc := map[string]any{
		"edition": "v2026", "country": "US", "state": "US-OK", "month": month, "list": testIDs(),
		"tables": map[string]any{
			"stateMonth":   tbl("US-OK", month, map[string]float64{common: 900}),
			"countryMonth": tbl("US", month, map[string]float64{common: 900, "sp01": 5}),
			"stateYear":    tbl("US-OK", 0, map[string]float64{"sp10": 900, "sp20": 900}),
			"countryYear":  tbl("US", 0, map[string]float64{"sp10": 900, "sp20": 900, "sp01": 5}),
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, fmt.Sprintf("counts-US-OK-%d.json", month))
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func testPack(t *testing.T) (pack string, december string) {
	t.Helper()
	dir := t.TempDir()
	december = answer(t, dir, 12, "sp10")
	answer(t, dir, 1, "sp20")
	pack = filepath.Join(t.TempDir(), "places.pack")
	if _, _, err := birdid.WritePlacesFile(dir, pack, time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return pack, december
}

func labels() *birdid.Labels { return &birdid.Labels{Edition: "v2026", IDs: testIDs()} }

func TestNoPlaceSettingsMeanNoPlace(t *testing.T) {
	wh, err := openWhere(&config.Config{}, labels(), nil, nil, 12, false, quiet)
	if err != nil || wh != nil {
		t.Fatalf("got %v, %v", wh, err)
	}
	// A nil place answers everything.
	if wh.Place() != nil || wh.Note() != "" || wh.Month() != 0 || wh.Credit() != "" {
		t.Fatal("a nil place is not empty")
	}
	wh.turn(1, quiet)
}

func TestThePlaceFollowsTheMonth(t *testing.T) {
	pack, _ := testPack(t)
	cfg := &config.Config{Country: "US", State: "US-OK", Places: pack}
	wh, err := openWhere(cfg, labels(), nil, nil, 12, false, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if wh.Month() != 12 || wh.Place() == nil || wh.Place().State() != "US-OK" {
		t.Fatalf("month %d, place %v", wh.Month(), wh.Place())
	}
	if !strings.Contains(wh.Note(), "US-OK, month 12") {
		t.Fatalf("note %q", wh.Note())
	}
	if !strings.Contains(wh.Credit(), "eBird Observation Dataset") {
		t.Fatal("the credit is missing")
	}
	// The state rule reads the state's all-year table, whatever the month.
	if rec, known := wh.Place().Recorded("sp01"); !known || rec {
		t.Fatalf("sp01 in the state: recorded %v, known %v", rec, known)
	}
	december := wh.Place()

	wh.turn(12, quiet)
	if wh.Place() != december {
		t.Fatal("the same month made a new place")
	}
	wh.turn(1, quiet)
	if wh.Month() != 1 || wh.Place() == december || !strings.Contains(wh.Note(), "month 1") {
		t.Fatalf("after the turn: month %d, note %q", wh.Month(), wh.Note())
	}
	// February is not in this pack: January stays in use.
	january := wh.Place()
	wh.turn(2, quiet)
	if wh.Month() != 1 || wh.Place() != january {
		t.Fatal("a month that cannot be loaded replaced the one in use")
	}
}

func TestAFixedMonthStays(t *testing.T) {
	pack, _ := testPack(t)
	cfg := &config.Config{Country: "US", State: "US-OK", Places: pack}
	wh, err := openWhere(cfg, labels(), nil, nil, 12, true, quiet)
	if err != nil {
		t.Fatal(err)
	}
	wh.turn(1, quiet)
	if wh.Month() != 12 {
		t.Fatalf("month %d", wh.Month())
	}
}

func TestTheCountsSettingWinsAndNeverTurns(t *testing.T) {
	pack, december := testPack(t)
	cfg := &config.Config{Counts: december, Country: "US", State: "US-OK", Places: pack}
	wh, err := openWhere(cfg, labels(), nil, nil, 1, false, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if wh.Month() != 0 || !strings.Contains(wh.Note(), "counts-US-OK-12.json") {
		t.Fatalf("month %d, note %q", wh.Month(), wh.Note())
	}
	before := wh.Place()
	wh.turn(1, quiet)
	if wh.Place() != before {
		t.Fatal("a counts file followed the month")
	}
}

func TestAPlaceThePackLacksIsSaidPlainly(t *testing.T) {
	pack, _ := testPack(t)
	for _, c := range []struct{ country, state, want string }{
		{"DE", "", "country"},
		{"US", "US-TX", "state"},
		{"US", "", "alone"},
	} {
		cfg := &config.Config{Country: c.country, State: c.state, Places: pack}
		_, err := openWhere(cfg, labels(), nil, nil, 12, false, quiet)
		if err == nil || !strings.Contains(err.Error(), "the country and state settings") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: %v", c.country, c.state, err)
		}
	}
	cfg := &config.Config{Country: "US", State: "US-OK", Places: filepath.Join(t.TempDir(), "none.pack")}
	if _, err := openWhere(cfg, labels(), nil, nil, 12, false, quiet); err == nil || !strings.Contains(err.Error(), "needs the place pack") {
		t.Errorf("a missing pack: %v", err)
	}
}

func TestThePlaceCanBeChangedWhileRunning(t *testing.T) {
	pack, december := testPack(t)
	w := newWhere(&config.Config{Places: pack}, labels(), nil, nil, 12, false)
	w.clock = func() time.Time { return time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC) }
	if info := w.Info(); info.PackMissing || len(info.Areas) == 0 || info.Species != 0 || w.Place() != nil {
		t.Fatalf("%+v", info)
	}
	commit, err := w.Prepare("US", "US-OK")
	if err != nil || w.Place() != nil {
		t.Fatalf("used before commit, or %v", err)
	}
	commit()
	if info := w.Info(); w.Place().State() != "US-OK" || info.Month != 12 || !info.Follows || info.Species == 0 {
		t.Fatalf("%+v", info)
	}
	w.turn(1, quiet)
	if w.Month() != 1 {
		t.Error("the chosen place does not follow the month")
	}
	if _, err := w.Prepare("US", "US-TX"); !errors.Is(err, birdid.ErrNotInPack) || w.Place().State() != "US-OK" {
		t.Errorf("a bad choice: %v", err)
	}
	if commit, err = w.Prepare("", ""); err != nil {
		t.Fatal(err)
	}
	commit()
	w.turn(12, quiet)
	if w.Place() != nil || w.Note() != "" {
		t.Error("somewhere else still narrows")
	}

	// A counts file is replaced by a choice made on the page.
	w, err = openWhere(&config.Config{Counts: december, Places: pack}, labels(), nil, nil, 1, false, quiet)
	if err != nil || !w.Info().CountsFile {
		t.Fatal(err)
	}
	if commit, err = w.Prepare("", ""); err != nil {
		t.Fatal(err)
	}
	commit()
	if w.Info().CountsFile || w.Place() != nil {
		t.Error("the counts file is still in use")
	}

	none := newWhere(&config.Config{Places: filepath.Join(t.TempDir(), "none.pack")}, labels(), nil, nil, 12, false)
	if !none.Info().PackMissing {
		t.Error("a missing pack is not said")
	}
	if _, err := none.Prepare("US", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%v", err)
	}
}
