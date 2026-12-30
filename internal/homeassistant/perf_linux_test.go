package homeassistant

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
)

func cpuTime() time.Duration {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// BenchmarkRefreshOfAYear measures what the minute's refresh costs on a year of
// made-up visits: 180,000 of 300 species, some common and some rare, some not
// named, some marked, a few species not answered.
func BenchmarkRefreshOfAYear(b *testing.B) {
	dir := b.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "lifercam.db"))
	if err != nil {
		b.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	must := func(query string, args ...any) {
		if _, err := tx.Exec(query, args...); err != nil {
			b.Fatal(err)
		}
	}
	const visits, species, runs = 180_000, 300, 400
	start := time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC)
	for r := range runs {
		must(`INSERT INTO runs (id, started_ms, mode, source) VALUES (?,?,'live','feeder')`, fmt.Sprintf("r%03d", r), r)
	}
	for sp := range species {
		if sp%20 != 0 {
			must(`INSERT INTO feeder (species, answer, at_ms) VALUES (?,'yes',0)`, fmt.Sprintf("sp%03d", sp))
		}
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range visits {
		sp := ""
		if i%8 != 0 {
			f := rnd.Float64()
			sp = fmt.Sprintf("sp%03d", int(f*f*f*species))
		}
		run, id := fmt.Sprintf("r%03d", i*runs/visits), fmt.Sprintf("v%06d", i)
		at := start.UnixMilli() + int64(i)*175_000
		must(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed) VALUES (?,?,'feeder',?,0.9,?,?,1,1)`, run, id, sp, at, at+8000)
		if i%37 == 0 {
			must(`INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES (?,?,'renamed',?,0)`, run, id, fmt.Sprintf("sp%03d", i%11))
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	db.Close()
	now := start.Add(visits * 175 * time.Second)
	t := topics{box: "lifercam_00000000", prefix: "homeassistant"}
	b.ResetTimer()
	cpu := cpuTime()
	listed, bytes := 0, 0
	for b.Loop() {
		// Everything a refresh works out, up to the sending.
		f, err := stats.LoadFeeder(st, now, time.UTC)
		if err != nil {
			b.Fatal(err)
		}
		ids := sortedKeys(f.Species)
		bytes = len(discovery(t, "", components(t, ids, birds, nil), nil)) + len(totals(f, 0))
		for _, id := range ids {
			bytes += len(speciesState(id, f.Species[id], birds, time.UTC))
		}
		if _, ok, err := st.EffVisitByID(f.Newest.Run, f.Newest.ID); err != nil || !ok {
			b.Fatal(ok, err)
		}
		listed = len(ids)
	}
	b.ReportMetric(float64((cpuTime()-cpu).Milliseconds())/float64(b.N), "cpu-ms/op")
	b.ReportMetric(float64(listed), "species")
	b.ReportMetric(float64(bytes), "payload-bytes")
}
