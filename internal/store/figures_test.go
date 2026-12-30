package store

import (
	"slices"
	"testing"
	"time"
)

// Figures read through species indexes; they must agree with EffVisits for
// every mix of program name, mark and feeder answer.
func TestFiguresCountTheSameVisitsAsEffVisits(t *testing.T) {
	s := open(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	live := beginRun(t, s, t0, "live")
	replay := beginRun(t, s, t0.Add(time.Hour), "replay")
	names := []string{"", "card", "wren", "jay"}
	marks := []struct{ verdict, species string }{
		{"", ""}, {VerdictRight, ""}, {VerdictNotBird, ""}, {VerdictRenamed, ""}, {VerdictRenamed, "card"}, {VerdictRenamed, "jay"},
	}
	n := int64(0)
	for _, run := range []string{live, replay} {
		for _, name := range names {
			for _, m := range marks {
				n++
				id := addVisit(t, s, run, n, t0.Add(time.Duration(n)*time.Hour), name, 0.9, nil, "")
				if m.verdict != "" {
					if err := s.SetMark(run, id, m.verdict, m.species); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	// Every mix of answers: none, yes, never.
	answers := []string{"", AnswerYes, AnswerNever}
	for i := range 27 {
		for j, sp := range names[1:] {
			a := answers[(i/[]int{1, 3, 9}[j])%3]
			var err error
			if a == "" {
				err = s.ClearFeeder(sp)
			} else {
				err = s.SetFeeder(sp, a)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, run := range []string{"", replay} {
			all, err := s.EffVisits(run, time.Time{}, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			for _, sp := range []string{"", "card", "wren", "jay"} {
				var want []time.Time // newest first
				var newest []string
				for _, e := range all {
					if e.Counted && (sp == "" || e.Species == sp) {
						want = append(want, e.Start)
						newest = append(newest, e.ID)
					}
				}
				var got []time.Time
				if err := s.EachCounted(run, sp, time.Time{}, time.Time{}, func(v Counted) { got = append(got, v.Start) }); err != nil {
					t.Fatal(err)
				}
				slices.SortFunc(got, func(a, b time.Time) int { return b.Compare(a) })
				if !slices.Equal(got, want) {
					t.Fatalf("answers %d, run %q, %q: counted %d, EffVisits %d", i, run, sp, len(got), len(want))
				}
				if sp == "" {
					continue
				}
				before := t0.Add(30 * time.Hour)
				k := slices.IndexFunc(want, func(x time.Time) bool { return x.Before(before) })
				last, ok, err := s.LastCountedBefore(run, sp, before)
				if err != nil || ok != (k >= 0) || (ok && !last.Equal(want[k])) {
					t.Fatalf("answers %d, run %q, %q: last before %v %v %v", i, run, sp, last, ok, err)
				}
				if run != "" {
					continue
				}
				list, err := s.NewestCounted(sp, 3)
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for _, e := range list {
					ids = append(ids, e.ID)
				}
				if !slices.Equal(ids, newest[:min(3, len(newest))]) {
					t.Fatalf("answers %d, %q: newest %v, want %v", i, sp, ids, newest)
				}
			}
		}
	}
}
