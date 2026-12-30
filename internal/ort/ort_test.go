package ort

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestVersion(t *testing.T) {
	if v := Version(); v != WantVersion {
		t.Fatalf("Version() = %q, want %q", v, WantVersion)
	}
	if WantVersion != "1.30.0" {
		t.Fatalf("WantVersion = %q", WantVersion)
	}
}

// A missing file, and a file that is not a model, are errors and never a
// crash.
func TestNewSessionErrors(t *testing.T) {
	dir := t.TempDir()
	if s, err := NewSession(filepath.Join(dir, "nope.onnx"), Options{Threads: 1}); err == nil {
		s.Close()
		t.Fatal("a missing model file gave a session")
	}
	junk := filepath.Join(dir, "junk.onnx")
	if err := os.WriteFile(junk, []byte("not a model"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := NewSession(junk, Options{Threads: 1, NoSpin: true, NoArena: true}); err == nil {
		s.Close()
		t.Fatal("a junk file gave a session")
	}
}

// models returns the folder named by LIFERCAM_MODELS, or skips.
func models(t *testing.T) string {
	t.Helper()
	d := os.Getenv("LIFERCAM_MODELS")
	if d == "" {
		t.Skip("LIFERCAM_MODELS is not set")
	}
	return d
}

func openYolox(t *testing.T, o Options) *Session {
	t.Helper()
	s, err := NewSession(filepath.Join(models(t), "yolox_s.onnx"), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func grey640() []float32 {
	in := make([]float32, 3*640*640)
	for i := range in {
		in[i] = 114
	}
	return in
}

func TestRealModelNamesAndRun(t *testing.T) {
	s := openYolox(t, Options{Threads: 2, NoSpin: true, NoArena: true})
	if err := s.CheckNames("images", "output"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckNames("images", "wrong"); err == nil {
		t.Fatal("wrong output name accepted")
	}
	if err := s.CheckNames("wrong", "output"); err == nil {
		t.Fatal("wrong input name accepted")
	}
	out, shape, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(shape) != 3 || shape[0] != 1 || shape[1] != 8400 || shape[2] != 85 {
		t.Fatalf("shape %v, want [1 8400 85]", shape)
	}
	if len(out) != 8400*85 {
		t.Fatalf("%d values", len(out))
	}
	// The buffer is reused when it is large enough.
	out2, _, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, out)
	if err != nil {
		t.Fatal(err)
	}
	if &out2[0] != &out[0] {
		t.Error("the output buffer was not reused")
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	s := openYolox(t, Options{Threads: 1})
	ctx := context.Background()
	if _, _, err := s.Run(ctx, make([]float32, 10), []int64{1, 3, 640, 640}, nil); err == nil {
		t.Error("a short input was accepted")
	}
	if _, _, err := s.Run(ctx, grey640(), nil, nil); err == nil {
		t.Error("an empty shape was accepted")
	}
}

func TestCancelledContext(t *testing.T) {
	s := openYolox(t, Options{Threads: 1})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.Run(ctx, grey640(), []int64{1, 3, 640, 640}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled Run gave %v, want context.Canceled", err)
	}
	// The session is still good afterwards: the terminate did not leak.
	if _, _, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, nil); err != nil {
		t.Fatalf("Run after a cancelled one: %v", err)
	}
}

// A context cancelled while the run is going stops it (or lets it finish);
// either way the answer is consistent and the session keeps working.
func TestCancelDuringRun(t *testing.T) {
	s := openYolox(t, Options{Threads: 1})
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, _, err := s.Run(ctx, grey640(), []int64{1, 3, 640, 640}, nil)
			done <- err
		}()
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	if _, _, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentRunsAreSerialised(t *testing.T) {
	s := openYolox(t, Options{Threads: 1})
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestClosedSession(t *testing.T) {
	s, err := NewSession(filepath.Join(models(t), "yolox_s.onnx"), Options{Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s.Close()
	if _, _, err := s.Run(context.Background(), grey640(), []int64{1, 3, 640, 640}, nil); err == nil {
		t.Fatal("Run on a closed session did not fail")
	}
}

// A run ONNX Runtime fails is marked, so that a caller can tell it from a call
// that never reached it.
func TestARunTheLibraryFailsIsMarkedErrRun(t *testing.T) {
	s, err := NewSession(tinyModel(t), Options{Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, _, err = s.Run(context.Background(), []float32{1, 2, 3}, []int64{3}, nil)
	if !errors.Is(err, ErrRun) {
		t.Fatalf("a wrong shape gave %v", err)
	}
	_, _, err = s.Run(context.Background(), []float32{1, 2, 3}, []int64{4}, nil)
	if err == nil || errors.Is(err, ErrRun) {
		t.Fatalf("too few values gave %v", err)
	}
}
