package birdid

// A finder on the graphics card can stop working while the program runs: the
// card's memory fills up with another program's, or the driver faults. The
// finder then moves to the processor, the picture that failed is looked at
// again there, and the caller sees no error. The card is not tried again until
// the next start.
//
// A borrowed finder belongs to one goroutine until it is given back, so that
// goroutine alone replaces its session. A finder that another goroutine holds,
// or an idle one, is replaced by whoever runs it next: once the card is lost,
// no run starts on it.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"unicode/utf8"

	"lifercam/internal/ort"
)

// finderSession is what the finder pool needs of an ort.Session.
type finderSession interface {
	Run(ctx context.Context, input []float32, shape []int64, out []float32) ([]float32, []int64, error)
	Close()
}

// openSession makes one finder session with the options o.
func (m *Model) openSession(o ort.Options) (finderSession, error) {
	if m.open != nil {
		return m.open(o)
	}
	s, err := ort.OpenWarm(m.detPath, o, []int64{1, 3, YoloxSize, YoloxSize}, "")
	if err != nil {
		return nil, err // not s: a nil *ort.Session is not a nil interface
	}
	return s, nil
}

// onCard says whether s runs on the graphics card.
func onCard(s finderSession) bool {
	switch s := s.(type) {
	case *ort.Session:
		return s.Provider == ort.OnCard
	case interface{ onCard() bool }: // a test's session
		return s.onCard()
	}
	return false
}

// FinderOn is where the finder runs now: ort.OnProcessor or ort.OnCard.
func (m *Model) FinderOn() string {
	if m.onCard.Load() {
		return ort.OnCard
	}
	return ort.OnProcessor
}

// runSession runs a borrowed finder on its filled in buffer, on the processor
// if the card has failed it or another finder.
func (m *Model) runSession(ctx context.Context, f *finder) ([]float32, []int64, error) {
	shape := []int64{1, 3, YoloxSize, YoloxSize}
	if f.card {
		m.finderMu.Lock()
		lost := m.cardLost
		m.finderMu.Unlock()
		if lost {
			if err := m.toProcessor(f); err != nil {
				return nil, nil, err
			}
		}
	}
	out, outShape, err := f.s.Run(ctx, f.in, shape, f.out)
	// Only a run that ONNX Runtime itself failed is taken for the card's
	// fault: the finder's input is always of the one right size, so it cannot
	// be the picture.
	if err == nil || !f.card || !errors.Is(err, ort.ErrRun) || ctx.Err() != nil {
		return out, outShape, err
	}
	m.loseCard(err)
	if perr := m.toProcessor(f); perr != nil {
		return nil, nil, fmt.Errorf("%w; and the bird finder could not be loaded on the processor: %w", err, perr)
	}
	return f.s.Run(ctx, f.in, shape, f.out)
}

// loseCard gives up the card for the finder, because of why.
func (m *Model) loseCard(why error) {
	m.finderMu.Lock()
	defer m.finderMu.Unlock()
	if m.cardLost {
		return
	}
	m.cardLost, m.cardWhy = true, why
	m.detOpts.CUDA = false
	// The card had one copy; the processor may have as many as were asked for.
	m.limit = max(m.cardLimit, m.limit)
	m.onCard.Store(false)
}

// toProcessor gives a borrowed card finder a processor session in place of its
// card one, and says so the first time. When that session cannot be loaded f is
// left as it is, and its next run tries again.
func (m *Model) toProcessor(f *finder) error {
	m.finderMu.Lock()
	o, why := m.detOpts, m.cardWhy
	m.finderMu.Unlock()
	s, err := m.openSession(o)
	if err != nil {
		return err
	}
	f.s.Close()
	f.s, f.card = s, false
	m.saidMoved.Do(func() {
		log := m.log
		if log == nil {
			log = slog.Default()
		}
		log.Warn("the bird finder failed on the graphics card, so it has moved to the processor; the card is not tried again until the next start", "reason", faultLine(why))
	})
	return nil
}

var faultStart = regexp.MustCompile(`(CUDA|CUBLAS|CUDNN) failure|(CUDNN|CUBLAS)_STATUS_`)

// faultLine is the short, one-line reason out of ONNX Runtime's long error:
// from the card library's own words where there are any, without the computer's
// name or the source lines.
func faultLine(err error) string {
	why := err.Error()
	if at := faultStart.FindStringIndex(why); at != nil {
		why = why[at[0]:]
	}
	why, _, _ = strings.Cut(why, "\n")
	why, _, _ = strings.Cut(why, " ; GPU=")
	why, _, _ = strings.Cut(why, " ; hostname=")
	why = strings.Join(strings.Fields(why), " ")
	const most = 200
	if len(why) > most {
		cut := most
		for !utf8.RuneStart(why[cut]) {
			cut--
		}
		why = why[:cut] + "..."
	}
	return why
}
