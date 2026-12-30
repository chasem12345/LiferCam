package web

import (
	"database/sql"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"lifercam/internal/stats"
	"lifercam/internal/store"
)

// BenchmarkSummaryOfAYear measures a summary over a year of made-up visits:
// 180,000 of 300 species, some common and some rare, some not named, some
// marked, a few species not answered, and 200 runs of sound a day. "figures" is
// the working out alone, "page" the whole page as served. The second half of the
// year is measured too, since it has as long a time before it to compare with.
func BenchmarkSummaryOfAYear(b *testing.B) {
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
	const visits, species, runs, heardADay = 180_000, 300, 400, 200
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
	for d := range 365 {
		for i := range heardADay {
			at := start.AddDate(0, 0, d).Add(time.Duration(i) * 4 * time.Minute).UnixMilli()
			must(`INSERT INTO heard (run, camera, species, start_ms, end_ms, p, windows) VALUES (?,'feeder',?,?,?,0.8,2)`,
				fmt.Sprintf("r%03d", d), fmt.Sprintf("sp%03d", rnd.IntN(40)), at, at+10_000)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	db.Close()
	now := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		b.Fatal(err)
	}
	where := &stats.Where{Lat: 35.59, Lon: -97.51}
	srv := &Server{Store: st, Names: names, Loc: loc, Now: func() time.Time { return now },
		Where: func() Whereabouts { return Whereabouts{Country: "US", State: "US-OK"} }}
	h := srv.Handler()
	for _, c := range []struct{ name, from, to string }{
		{"year", "2026-01-01", "2026-12-31"}, {"secondhalf", "2026-07-02", "2026-12-31"},
		{"month", "2026-12-01", "2026-12-31"}, {"day", "2026-12-30", "2026-12-30"},
	} {
		from, _ := time.ParseInLocation(dayFormat, c.from, loc)
		to, _ := time.ParseInLocation(dayFormat, c.to, loc)
		b.Run("figures/"+c.name, func(b *testing.B) {
			var sm stats.Summary
			for b.Loop() {
				if sm, err = stats.LoadSummary(st, from, to, now, loc, where); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(sm.Visits), "visits")
		})
		b.Run("page/"+c.name, func(b *testing.B) {
			var n int
			for b.Loop() {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/summary?from="+c.from+"&to="+c.to, nil))
				body, _ := io.ReadAll(w.Result().Body)
				if n = len(body); w.Code != 200 || n < 2000 {
					b.Fatal(w.Code, n)
				}
			}
			b.ReportMetric(float64(n), "page-bytes")
		})
	}
	b.Run("checkcards", func(b *testing.B) {
		// What every page of the program pays for the number on the Check tab.
		for b.Loop() {
			if _, err := srv.checkCards(0); err != nil {
				b.Fatal(err)
			}
		}
	})
}
