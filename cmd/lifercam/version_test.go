package main

import (
	"testing"
	"time"
)

func TestTheBuildComesFromWhatTheImageWasToldElseFromGosOwnStamp(t *testing.T) {
	defer func(c, w string) { commit, committed = c, w }(commit, committed)
	commit, committed = "5657f8c7a1b2c3d4e5f60718293a4b5c6d7e8f90", "2026-12-26T08:55:00-06:00"
	b := build()
	if b.Commit != "5657f8c7a1b2" || !b.Committed.Equal(time.Date(2026, 12, 26, 14, 55, 0, 0, time.UTC)) || b.Changed {
		t.Errorf("told a commit: %+v", b)
	}
	// A time that cannot be read is left out, not guessed.
	commit, committed = "5657f8c", "yesterday"
	if b = build(); b.Commit != "5657f8c" || !b.Committed.IsZero() {
		t.Errorf("an odd time: %+v", b)
	}
	// Told nothing, it must not fail: a test binary carries no stamp.
	commit, committed = "", ""
	if b = build(); len(b.Commit) > 12 {
		t.Errorf("told nothing: %+v", b)
	}
}
