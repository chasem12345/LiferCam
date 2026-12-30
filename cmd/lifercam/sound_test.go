package main

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"lifercam/internal/sound"
	"lifercam/internal/store"
)

func TestTheSoundOfAHeardBirdIsWrittenUnlessItIsRuledOut(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	start := time.Now().Truncate(time.Millisecond)
	if err := st.BeginRun(store.Run{ID: "r", Started: start, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	runs := []sound.Run{{ID: "wren", To: 5 * time.Second, Start: start, End: start.Add(5 * time.Second), P: 0.9},
		{ID: "jay", To: 5 * time.Second, Start: start, End: start.Add(5 * time.Second), P: 0.9}}
	if err := saveHeard(st, "r")("feeder", runs); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFeeder("jay", store.AnswerNever); err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if err := keepSound(st, "r")(context.Background(), "feeder", r, make([]int16, 7*sound.SampleRate)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.HeardRuns("r", time.Time{}, time.Time{})
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for _, h := range got {
		if (h.SoundFile != "") != (h.Species == "wren") {
			t.Errorf("%+v", h)
		}
	}
}
