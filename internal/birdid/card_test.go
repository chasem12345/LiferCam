package birdid

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"lifercam/internal/core"
	"lifercam/internal/ort"
)

// errCard is what a failing card gives, as ONNX Runtime words it.
var errCard = fmt.Errorf("onnxruntime Run: Non-zero status code returned. /src/cuda_call.cc:129 CUBLAS failure 1: the library was not initialized ; GPU=0 ; hostname=BENCH ; expr=cublasCreate(&cublas_handle_); \n%w", ort.ErrRun)

// fakeSessions stands in for ONNX Runtime: sessions on a "card" that can be
// made to fail, and on the processor.
type fakeSessions struct {
	fail       error        // what a run on the card gives once broken
	broken     atomic.Bool  // the card has failed
	noCPU      atomic.Bool  // processor sessions cannot be loaded
	cardRuns   atomic.Int64 // runs started on the card
	cardClosed atomic.Int64
	cpuOpened  atomic.Int64
}

type fakeSession struct {
	all    *fakeSessions
	card   bool
	closed atomic.Bool
}

func (s *fakeSession) onCard() bool { return s.card }

func (s *fakeSession) Close() {
	if !s.closed.Swap(true) && s.card {
		s.all.cardClosed.Add(1)
	}
}

func (s *fakeSession) Run(ctx context.Context, _ []float32, _ []int64, _ []float32) ([]float32, []int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s.closed.Load() {
		return nil, nil, errors.New("run on a closed session")
	}
	if s.card {
		s.all.cardRuns.Add(1)
		if s.all.broken.Load() {
			return nil, nil, s.all.fail
		}
	}
	// No bird anywhere.
	return make([]float32, yoloxAnchors*yoloxValues), []int64{1, yoloxAnchors, yoloxValues}, nil
}

func (a *fakeSessions) open(o ort.Options) (finderSession, error) {
	if !o.CUDA {
		if a.noCPU.Load() {
			return nil, errors.New("no memory for it")
		}
		a.cpuOpened.Add(1)
	}
	return &fakeSession{all: a, card: o.CUDA}, nil
}

// lines counts what is logged.
type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// cardModel is a Model whose finder is loaded on the fake card, with copies
// finders there and room for four on the processor.
func cardModel(t *testing.T, a *fakeSessions, copies int) (*Model, *lines) {
	t.Helper()
	out := &lines{}
	m := &Model{MinScore: BoxMin, open: a.open, log: slog.New(slog.NewTextHandler(out, nil)),
		detOpts: ort.Options{Threads: 2, CUDA: true}, limit: copies, cardLimit: 4,
		free: make(chan *finder, 4), done: make(chan struct{})}
	m.onCard.Store(true)
	for range copies {
		f, err := m.newFinder()
		if err != nil {
			t.Fatal(err)
		}
		m.free <- f
		m.made++
	}
	t.Cleanup(m.Close)
	return m, out
}

var black = make([]byte, 3*core.DetSize*core.DetSize)

func TestAFinderThatFailsOnTheCardMovesToTheProcessorAndSaysSoOnce(t *testing.T) {
	a := &fakeSessions{fail: errCard}
	m, out := cardModel(t, a, 1)
	ctx := context.Background()
	if _, err := m.DetectDet(ctx, black, 1); err != nil || m.FinderOn() != ort.OnCard {
		t.Fatalf("before the fault: on %q, %v", m.FinderOn(), err)
	}
	a.broken.Store(true)
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for range 3 {
		if _, _, err := m.Detect(ctx, img); err != nil {
			t.Fatal(err)
		}
		if _, err := m.DetectDet(ctx, black, 1); err != nil {
			t.Fatal(err)
		}
	}
	if m.FinderOn() != ort.OnProcessor {
		t.Fatalf("the finder is on %q", m.FinderOn())
	}
	if a.cardRuns.Load() != 2 || a.cardClosed.Load() != 1 || a.cpuOpened.Load() != 1 {
		t.Fatalf("%d runs on the card, %d card sessions closed, %d processor ones opened", a.cardRuns.Load(), a.cardClosed.Load(), a.cpuOpened.Load())
	}
	said := out.String()
	if strings.Count(said, "\n") != 1 || !strings.Contains(said, "level=WARN") ||
		!strings.Contains(said, `reason="CUBLAS failure 1: the library was not initialized"`) || strings.Contains(said, "BENCH") {
		t.Fatalf("logged %q", said)
	}
}

func TestCallersAtOnceAllGetAnAnswerThroughTheSwitch(t *testing.T) {
	// The card has one copy in the program; with more, some are held by other
	// goroutines and some idle at the moment of the switch.
	for _, copies := range []int{1, 3} {
		a := &fakeSessions{fail: errCard}
		m, out := cardModel(t, a, copies)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range 6 {
					if i == 3 && j == 2 {
						a.broken.Store(true)
					}
					if _, err := m.DetectDet(context.Background(), black, 1); err != nil {
						t.Error(err)
						return
					}
					_ = m.FinderOn()
					_ = m.Finders()
				}
			}()
		}
		wg.Wait()
		// One more round surely comes after the fault.
		if _, err := m.DetectDet(context.Background(), black, 1); err != nil {
			t.Fatal(err)
		}
		if n := m.Finders(); n > 4 {
			t.Errorf("%d finders", n)
		}
		if n := strings.Count(out.String(), "\n"); n > 1 {
			t.Errorf("%d lines logged: %s", n, out)
		}
		m.Close()
		if a.cardClosed.Load() != int64(copies) {
			t.Errorf("%d of %d card sessions closed", a.cardClosed.Load(), copies)
		}
	}
}

func TestWhenTheProcessorCannotTakeOverTheErrorComesBack(t *testing.T) {
	a := &fakeSessions{fail: errCard}
	m, out := cardModel(t, a, 1)
	a.broken.Store(true)
	a.noCPU.Store(true)
	_, err := m.DetectDet(context.Background(), black, 1)
	if !errors.Is(err, ort.ErrRun) || !strings.Contains(err.Error(), "no memory for it") {
		t.Fatalf("got %v", err)
	}
	// The card is not run again, and the next picture tries the processor.
	if _, err := m.DetectDet(context.Background(), black, 1); err == nil || a.cardRuns.Load() != 1 {
		t.Fatalf("%d runs on the card, %v", a.cardRuns.Load(), err)
	}
	if out.String() != "" {
		t.Fatalf("logged a move that did not happen: %s", out)
	}
	a.noCPU.Store(false)
	if _, err := m.DetectDet(context.Background(), black, 1); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("logged %q", out)
	}
}

func TestOnlyAFailedRunGivesUpTheCard(t *testing.T) {
	for name, fail := range map[string]error{
		"cancelled":    context.Canceled,
		"not from ORT": errors.New("onnxruntime: session is closed"),
	} {
		a := &fakeSessions{fail: fail}
		m, _ := cardModel(t, a, 1)
		a.broken.Store(true)
		if _, err := m.DetectDet(context.Background(), black, 1); !errors.Is(err, fail) {
			t.Errorf("%s: got %v", name, err)
		}
		if m.FinderOn() != ort.OnCard || a.cpuOpened.Load() != 0 {
			t.Errorf("%s: the card was given up", name)
		}
	}
}

// failsAfter is a real card session made to fail.
type failsAfter struct{ *ort.Session }

func (failsAfter) onCard() bool { return true }
func (failsAfter) Run(context.Context, []float32, []int64, []float32) ([]float32, []int64, error) {
	return nil, nil, errCard
}

// With LIFERCAM_GPU_ORT (see internal/ort) and LIFERCAM_MODELS: the finder is
// loaded on the real card, its run is made to fail, and the processor's session
// takes over in the same program.
func TestTheRealFinderMovesOffTheRealCard(t *testing.T) {
	dir := os.Getenv("LIFERCAM_MODELS")
	if os.Getenv("LIFERCAM_GPU_ORT") == "" || dir == "" {
		t.Skip("LIFERCAM_GPU_ORT and LIFERCAM_MODELS are not both set")
	}
	m, err := LoadWith(dir, Options{Options: DefaultOptions(), FinderCUDA: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.FinderOn() != ort.OnCard {
		t.Fatalf("the finder is on the %s: %s", m.FinderOn(), m.CardNote)
	}
	// A real run on the card first, so that there is something to tear down.
	if _, err := m.DetectDet(context.Background(), black, 1); err != nil {
		t.Fatal(err)
	}
	f := <-m.free
	f.s = failsAfter{f.s.(*ort.Session)}
	m.free <- f
	if _, err := m.DetectDet(context.Background(), black, 1); err != nil {
		t.Fatal(err)
	}
	if m.FinderOn() != ort.OnProcessor {
		t.Fatalf("the finder is on %q", m.FinderOn())
	}
}
