package main

import (
	"strings"
	"testing"
	"time"

	"lifercam/internal/store"
)

func TestTheFileHasOneLineForEachLabel(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	l := store.Label{Run: "r", ID: "v", Camera: "front\tyard", Start: at, At: at, Name: "card", P: 0.5,
		From: store.FromLabelPage, Drawn: "unsure", Pictures: []string{"/a.jpg", "/b.jpg"}}
	var labels []store.Label
	for _, m := range [][2]string{{store.VerdictRight, ""}, {store.VerdictRenamed, "jay"}, {store.VerdictRenamed, ""}, {store.VerdictNotBird, ""}, {store.VerdictUnclear, ""}} {
		l.Verdict, l.Species = m[0], m[1]
		labels = append(labels, l)
	}
	var b strings.Builder
	if err := write(&b, labels, time.UTC); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 6 || lines[1] != "r\tv\tfront yard\t2026-12-23T10:00:00+00:00\tcard\t0.5000\tcard\tlabel\tunsure\t2026-12-23T10:00:00+00:00\t/a.jpg|/b.jpg" {
		t.Fatalf("%q", lines)
	}
	for i, want := range []string{"card", "jay", "unknown", "notbird", "unclear"} {
		if got := strings.Split(lines[i+1], "\t")[6]; got != want {
			t.Errorf("line %d says %q, want %q", i+1, got, want)
		}
	}
}
