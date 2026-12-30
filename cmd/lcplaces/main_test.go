package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func answer(t *testing.T, dir, country, state string, month int, extra map[string]float64) {
	t.Helper()
	var list []string
	for i := 0; i < 60; i++ {
		list = append(list, fmt.Sprintf("sp%02d", i))
	}
	rec := map[string]float64{"sp01": 4, "sp02": 9}
	for k, v := range extra {
		rec[k] = v
	}
	tbl := func(area string, m int) map[string]any {
		return map[string]any{"area": area, "month": m, "n": 100, "records": rec}
	}
	doc := map[string]any{"edition": "v2026", "country": country, "month": month, "list": list,
		"tables": map[string]any{"countryMonth": tbl(country, month), "countryYear": tbl(country, 0)}}
	name := fmt.Sprintf("counts-%s-%d.json", country, month)
	if state != "" {
		doc["state"] = state
		doc["tables"].(map[string]any)["stateMonth"] = tbl(state, month)
		doc["tables"].(map[string]any)["stateYear"] = tbl(state, 0)
		name = fmt.Sprintf("counts-%s-%d.json", state, month)
	}
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func call(args ...string) (int, string, string) {
	var out, errb strings.Builder
	code := run(args, &out, &errb, func() time.Time { return time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC) })
	return code, out.String(), errb.String()
}

func TestPackAndShow(t *testing.T) {
	dir := t.TempDir()
	answer(t, dir, "US", "", 12, nil)
	answer(t, dir, "US", "US-OK", 12, nil)
	answer(t, dir, "US", "US-OK", 1, nil)
	pack := filepath.Join(t.TempDir(), "places.pack")
	code, out, errs := call("pack", "-in", dir, "-out", pack)
	if code != 0 {
		t.Fatalf("pack: %d %s %s", code, out, errs)
	}
	for _, w := range []string{"Packed 3 answer files", "read it back", "missing something (not an error)", "US-AL: no months", "US: months 1-11 missing", "US-OK: months 2-11 missing"} {
		if !strings.Contains(out, w) {
			t.Errorf("pack output lacks %q:\n%s", w, out)
		}
	}
	code, out, errs = call("show", pack)
	if code != 0 || !strings.Contains(out, "US-OK    1,12") || !strings.Contains(out, "EOD") || !strings.Contains(out, "3 answers") {
		t.Errorf("show: %d\n%s%s", code, out, errs)
	}
	code, out, errs = call("show", pack, "-country", "US", "-state", "US-OK", "-month", "12")
	if code != 0 || !strings.Contains(out, "US-OK, month 12") || !strings.Contains(out, "country list: 60 species") || !strings.Contains(out, "100 records, 2 species") {
		t.Errorf("show one: %d\n%s%s", code, out, errs)
	}
	code, out, errs = call("show", pack, "-country", "US", "-state", "US-ZZ", "-month", "12")
	if code != 1 || !strings.Contains(errs, "not in the place pack") {
		t.Errorf("unknown state: %d %s %s", code, out, errs)
	}
}

func TestPackRefusesAndUsage(t *testing.T) {
	dir := t.TempDir()
	answer(t, dir, "US", "US-OK", 12, nil)
	answer(t, dir, "US", "US-TX", 12, map[string]float64{"sp05": 1}) // a country table that differs
	out := filepath.Join(t.TempDir(), "p")
	code, _, errs := call("pack", "-in", dir, "-out", out)
	if code != 1 || !strings.Contains(errs, "counts-US-OK-12.json") || !strings.Contains(errs, "counts-US-TX-12.json") {
		t.Errorf("%d %s", code, errs)
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("a pack was written")
	}
	for _, args := range [][]string{{}, {"nope"}, {"pack"}, {"pack", "-in", dir}, {"show"}, {"show", "-country", "US"}} {
		if code, _, _ := call(args...); code != 2 {
			t.Errorf("%v: code %d", args, code)
		}
	}
}
