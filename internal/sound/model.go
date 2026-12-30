package sound

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"lifercam/internal/ort"
)

// The files of the models folder and the names of their tensors.
const (
	BackboneFile = "perch_v2_backbone_f32.onnx"
	HeadFile     = "head_birds_f16.onnx"
	LabelFile    = "perch-avilist.json"

	backboneIn      = "inputs"
	backbonePooled  = "embedding" // the first output; not used
	backboneSpatial = "spatial_embedding"
	headIn          = "spatial_embedding"
	headOut         = "label"
)

// spatialShape is the shape of the backbone's spatial embedding for one window.
var spatialShape = []int64{1, 16, 4, 1536}

// Options tunes a Model.
type Options struct {
	// Threads is how many threads one model run may use; 0 means 1.
	Threads int
	// CUDA asks for the networks to run on the graphics card (see
	// ort.Options.CUDA).
	CUDA bool
}

// Model is the two loaded networks and the label map. Window may be called
// from any goroutine; calls take turns.
type Model struct {
	Labels *LabelMap
	// LoadBackbone and LoadHead are how long each network took to load.
	LoadBackbone, LoadHead time.Duration
	// On is where the backbone, nearly all the work, runs (ort.OnProcessor or
	// ort.OnCard). CardNote says why it is not on the card when that was asked
	// for; "" otherwise.
	On, CardNote string

	mu                      sync.Mutex
	backbone, head          *ort.Session
	in, spatial, logitSpace []float32
}

// Load reads the label map and both networks from dir, one after the other so
// their peaks of memory do not overlap, and checks that they are the files
// expected: the tensor names, and a head as wide as the label map.
func Load(dir string, o Options) (*Model, error) {
	labels, err := ReadLabelMap(filepath.Join(dir, LabelFile))
	if err != nil {
		return nil, err
	}
	// NoSpin as for the picture models: the box shares its processor with the
	// camera readers.
	oo := ort.Options{Threads: max(o.Threads, 1), NoSpin: true, CUDA: o.CUDA}
	m := &Model{Labels: labels, in: make([]float32, Window)}
	t := time.Now()
	if m.backbone, err = ort.OpenWarm(filepath.Join(dir, BackboneFile), oo, []int64{1, Window}, backboneSpatial); err != nil {
		return nil, err
	}
	m.On, m.CardNote = m.backbone.Provider, m.backbone.Note
	m.LoadBackbone = time.Since(t)
	t = time.Now()
	oo.CUDA = m.On == ort.OnCard
	if m.head, err = ort.OpenWarm(filepath.Join(dir, HeadFile), oo, spatialShape, headOut); err != nil {
		m.Close()
		return nil, err
	}
	m.LoadHead = time.Since(t)
	if m.CardNote == "" {
		m.CardNote = m.head.Note
	}
	if err := m.check(); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

func (m *Model) check() error {
	if err := m.backbone.CheckNames(backboneIn, backbonePooled); err != nil {
		return fmt.Errorf("sound: %s is not the model expected: %w", BackboneFile, err)
	}
	if !slices.Contains(m.backbone.Outputs, backboneSpatial) {
		return fmt.Errorf("sound: %s has no output %q", BackboneFile, backboneSpatial)
	}
	if err := m.head.CheckNames(headIn, headOut); err != nil {
		return fmt.Errorf("sound: %s is not the model expected: %w", HeadFile, err)
	}
	shape, err := m.head.OutputShape(headOut)
	if err != nil {
		return err
	}
	if len(shape) != 2 {
		return fmt.Errorf("sound: the head's output has shape %v, want [1 labels]", shape)
	}
	return m.Labels.CheckWidth(int(shape[1]))
}

// Window scores one window of sound: up to Window samples of 32 kHz mono in
// [-1, 1], padded with zeros when shorter. It normalises a copy, so samples
// is not changed. The result holds every species of the label map.
func (m *Model) Window(ctx context.Context, samples []float32) ([]Score, error) {
	if len(samples) > Window {
		return nil, fmt.Errorf("sound: %d samples are more than one window (%d)", len(samples), Window)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.backbone == nil || m.head == nil {
		return nil, errors.New("sound: the model is closed")
	}
	clear(m.in[copy(m.in, samples):])
	Normalise(m.in)
	spatial, shape, err := m.backbone.RunNamed(ctx, m.in, []int64{1, Window}, backboneSpatial, m.spatial)
	if err != nil {
		return nil, err
	}
	m.spatial = spatial
	if !slices.Equal(shape, spatialShape) {
		return nil, fmt.Errorf("sound: the backbone gave shape %v, want %v", shape, spatialShape)
	}
	logits, _, err := m.head.RunNamed(ctx, spatial, spatialShape, headOut, m.logitSpace)
	if err != nil {
		return nil, err
	}
	m.logitSpace = logits
	return m.Labels.Scores(logits)
}

// Close frees both networks. It is safe to call twice.
func (m *Model) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.backbone != nil {
		m.backbone.Close()
		m.backbone = nil
	}
	if m.head != nil {
		m.head.Close()
		m.head = nil
	}
}
