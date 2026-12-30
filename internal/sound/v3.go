package sound

// A second model: the BirdNET+ V3.0 model (Apache-2.0, K. Lisa Yang Center /
// TU Chemnitz), Zenodo record 24362980, version 3.0.1. The live program uses
// it when the soundModel setting is "birdnet3"; Perch is the default.
// cmd/lcsound runs either, so the two can be measured on the same sound.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"lifercam/internal/ort"
)

// The files of the second model's folder and the names of its tensors. The
// model file is the publisher's own; the label map is made from the
// publisher's labels by tools/birdnet3map.
const (
	V3File      = "BirdNET+_V3.0_Global_12K_FP32.onnx"
	V3LabelFile = "birdnet3-avilist.json"

	v3In  = "input"       // float32 [batch, samples], 32 kHz mono in [-1, 1]
	v3Out = "predictions" // float32 [batch, classes], already sigmoid
)

// V3 is the loaded second model. Window may be called from any goroutine;
// calls take turns.
type V3 struct {
	Labels *LabelMap
	// Loaded is how long the network took to load.
	Loaded time.Duration

	mu       sync.Mutex
	net      *ort.Session
	in, outs []float32
}

// LoadV3 reads the label map and the network from dir.
func LoadV3(dir string, o Options) (*V3, error) {
	labels, err := ReadLabelMap(filepath.Join(dir, V3LabelFile))
	if err != nil {
		return nil, err
	}
	m := &V3{Labels: labels, in: make([]float32, V3Shape.Window)}
	t := time.Now()
	oo := ort.Options{Threads: max(o.Threads, 1), NoSpin: true, CUDA: o.CUDA}
	if m.net, err = ort.OpenWarm(filepath.Join(dir, V3File), oo, []int64{1, int64(V3Shape.Window)}, v3Out); err != nil {
		return nil, err
	}
	m.Loaded = time.Since(t)
	if err := m.check(); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

func (m *V3) check() error {
	if err := m.net.CheckNames(v3In, v3Out); err != nil {
		return fmt.Errorf("sound: %s is not the model expected: %w", V3File, err)
	}
	shape, err := m.net.OutputShape(v3Out)
	if err != nil {
		return err
	}
	if len(shape) != 2 {
		return fmt.Errorf("sound: the output of %s has shape %v, want [batch classes]", V3File, shape)
	}
	return m.Labels.CheckWidth(int(shape[1]))
}

// Shape says the model takes 3 s windows (V3Shape).
func (m *V3) Shape() Shape { return V3Shape }

// Window scores one window of sound: up to V3Shape.Window samples of 32 kHz
// mono in [-1, 1], padded with zeros when shorter. The sound goes in as it is:
// the publisher's description asks for no scaling (Perch's peak scaling is
// Perch's), and samples is not changed.
func (m *V3) Window(ctx context.Context, samples []float32) ([]Score, error) {
	if len(samples) > V3Shape.Window {
		return nil, fmt.Errorf("sound: %d samples are more than one window (%d)", len(samples), V3Shape.Window)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.net == nil {
		return nil, errors.New("sound: the model is closed")
	}
	clear(m.in[copy(m.in, samples):])
	out, _, err := m.net.RunNamed(ctx, m.in, []int64{1, int64(len(m.in))}, v3Out, m.outs)
	if err != nil {
		return nil, err
	}
	m.outs = out
	return probabilities(m.Labels, out)
}

// probabilities checks that a model's outputs are probabilities (0 to 1, so
// that the floors mean what they say: not logits, not NaN) and folds them into
// species.
func probabilities(m *LabelMap, out []float32) ([]Score, error) {
	for i, p := range out {
		if !(p >= 0 && p <= 1) {
			return nil, fmt.Errorf("sound: output %d is %v, not a probability", i, p)
		}
	}
	return m.Probabilities(out)
}

// Close frees the network. It is safe to call twice.
func (m *V3) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.net != nil {
		m.net.Close()
		m.net = nil
	}
}
