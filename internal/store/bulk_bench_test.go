package store

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestBulkActionsOnAYear times each action on 1,000 of a year's 180,000
// visits. It is slow to set up, so it only runs when asked:
// LIFERCAM_YEAR=1 go test -run BulkActionsOnAYear -v ./internal/store
func TestBulkActionsOnAYear(t *testing.T) {
	if !yearAsked() {
		t.Skip("set LIFERCAM_YEAR=1 to time the bulk actions on a year of visits")
	}
	s := open(t)
	const visits, runs = 180_000, 400
	run := func(i int) string { return fmt.Sprintf("r%03d", i*runs/visits) }
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	must := func(query string, args ...any) {
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for r := range runs {
		must(`INSERT INTO runs (id, started_ms, mode, source) VALUES (?,?,'live','feeder')`, fmt.Sprintf("r%03d", r), r)
	}
	for i := range visits {
		id, at := fmt.Sprintf("v%06d", i), ms(bulkT0)+int64(i)*175_000
		must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file) VALUES (?,?,'feeder','card',0.9,?,?,1,1,?)`,
			run(i), id, at, at+8000, fmt.Sprintf("%s/feeder/t%06d-0.jpg", run(i), i))
		must(`INSERT INTO tracks (run, camera, id, visit_id, start_ms, end_ms, hits, max_score) VALUES (?,'feeder',?,?,?,?,9,0.9)`, run(i), i, id, at, at+8000)
		for n := range 3 {
			must(`INSERT INTO shots (run, camera, track_id, n, time_ms, file) VALUES (?,'feeder',?,?,?,?)`,
				run(i), i, n, at, fmt.Sprintf("%s/feeder/t%06d-%d.jpg", run(i), i, n))
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// Real files for the visits that will be deleted.
	var refs []VisitRef
	var files []string
	for i := visits - 1000; i < visits; i++ {
		refs = append(refs, VisitRef{run(i), fmt.Sprintf("v%06d", i)})
		for n := range 3 {
			files = append(files, fmt.Sprintf("%s/feeder/t%06d-%d.jpg", run(i), i, n))
		}
	}
	writeSmall(t, s, files, color.RGBA{1, 2, 3, 255})
	timed := func(what string, f func() error) {
		t0 := time.Now()
		if err := f(); err != nil {
			t.Fatal(what, err)
		}
		t.Logf("%s on 1000 of %d visits: %v", what, visits, time.Since(t0).Round(time.Millisecond))
	}
	for _, action := range []string{BulkRight, BulkNotBird, BulkRenamed, BulkClear, BulkKeep, BulkUnkeep} {
		// Something for clearing and for stopping to take off.
		if before := map[string]string{BulkClear: BulkNotBird, BulkUnkeep: BulkKeep}[action]; before != "" {
			if _, err := s.ApplyBulk(before, "", refs); err != nil {
				t.Fatal(err)
			}
		}
		var c Change
		timed(action, func() (err error) { c, err = s.ApplyBulk(action, "", refs); return })
		if c.ID != 0 {
			timed("undo of "+action, func() error { _, err := s.UndoChange(c.ID); return err })
		}
	}
	if _, err := s.ApplyBulk(BulkUnkeep, "", refs); err != nil {
		t.Fatal(err)
	}
	timed("asking before delete", func() error { _, err := s.CanDelete(refs, ""); return err })
	timed("delete, with 3000 files", func() error { _, err := s.DeleteVisits(refs, ""); return err })
}

func yearAsked() bool { return os.Getenv("LIFERCAM_YEAR") != "" }

func writeSmall(t *testing.T, s *Store, files []string, c color.RGBA) {
	t.Helper()
	data := []byte{c.R, c.G, c.B}
	for _, f := range files {
		p := filepath.Join(s.MediaDir(), filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
