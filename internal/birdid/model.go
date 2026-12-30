package birdid

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"lifercam/internal/core"
	"lifercam/internal/ort"
)

// File names inside the models folder (the same release LiferList uses).
const (
	DetectorFile   = "yolox_s.onnx"
	ClassifierFile = "bioclip2_vision_int8.onnx"
)

// DefaultThreads is how many threads one model run may use: half the logical
// processors, at least 1 and at most 6 (more threads stopped paying on the
// measured PC).
func DefaultThreads() int { return min(max(runtime.NumCPU()/2, 1), 6) }

// DefaultFinderThreads is how many threads one finder run may use. The finder
// runs on every frame of every camera, so what counts is the work a frame
// costs, not how soon one run ends, and each added thread buys less: measured
// with one camera, 2 threads cost 1.26 processor cores where 6 cost 1.71.
func DefaultFinderThreads() int { return min(max(runtime.NumCPU()/4, 2), 3) }

// DefaultMaxFinders is how many finders may run at the same moment.
func DefaultMaxFinders() int { return min(max(runtime.NumCPU()/2, 1), 4) }

// DefaultOptions are the settings the program runs the models with: NoSpin so
// the worker threads sleep after a run and leave the CPU to the camera readers.
func DefaultOptions() ort.Options {
	return ort.Options{Threads: DefaultThreads(), NoSpin: true}
}

// Options says how the two networks are run.
type Options struct {
	// Options is for the namer, and for the finder too where the fields
	// below do not say otherwise.
	ort.Options
	// FinderThreads is how many threads one finder run may use; 0 for the
	// same as the namer.
	FinderThreads int
	// MaxFinders is how many finder runs may go on at the same moment; 0 for
	// one. Each is a copy of the network of its own, made the first time it
	// is needed.
	MaxFinders int
	// FinderCUDA and NamerCUDA ask for that network to run on the graphics
	// card (see ort.Options.CUDA, which asks for both). A finder on the card
	// has one copy: a run takes a few milliseconds, and every copy would take
	// card memory of its own.
	FinderCUDA, NamerCUDA bool
	// FinderModel is another finder network to run in place of DetectorFile
	// from the models folder, and FinderKind says what kind it is: FinderYOLOX
	// (also "") or FinderYOLO26. They are for measuring one against another.
	FinderModel, FinderKind string
	// Log is where a finder that has to leave the card says so; nil for
	// slog.Default().
	Log *slog.Logger
}

// finder is one copy of the finder network with its own buffers.
type finder struct {
	s       finderSession
	card    bool // s runs on the graphics card
	in, out []float32
}

// Model holds the loaded networks and the species list.
//
// The namer side (Classify, Embed, NameCrops) keeps its buffers behind one
// lock, so two namer runs take turns. The finder side (Detect, DetectDet) has
// up to MaxFinders copies of the network, so that many finder runs go on at
// once: two cameras do not wait for each other, and the look at a picture
// from the large stream does not hold up the frames. A finder run and a namer
// run never wait for each other.
//
// A finder on the card that fails while running moves to the processor, once
// and for as long as the Model lives (see card.go).
type Model struct {
	embed        *ort.Session
	Labels       *Labels
	LoadDetector time.Duration
	LoadEmbedder time.Duration
	LoadLabels   time.Duration

	// NamerOn is where the namer runs (ort.OnProcessor or ort.OnCard); FinderOn
	// says the same of the finder. CardNote says why a network that was asked
	// to run on the card was loaded on the processor; "" otherwise.
	NamerOn  string
	CardNote string

	// MinScore is the lowest finder score DetectDet returns. It starts at
	// BoxMin; set it before the first call, not while calls are running.
	MinScore float64

	stamp string

	// The finders. free holds the idle ones; made counts all of them.
	yolo26   bool // the finder is a YOLO26, not a YOLOX
	detPath  string
	detOpts  ort.Options
	finderMu sync.Mutex
	free     chan *finder
	done     chan struct{} // closed by Close
	made     int
	limit    int
	closed   bool

	// The finder's move off a faulty card (card.go). open makes one finder
	// session, nil for openFinder; tests put a failing one here. cardLost and
	// cardLimit are guarded by finderMu.
	open      func(ort.Options) (finderSession, error)
	onCard    atomic.Bool // the finder is on the card
	cardLost  bool
	cardWhy   error     // the fault that lost it
	saidMoved sync.Once // the one warning
	cardLimit int       // the limit once off the card
	log       *slog.Logger

	bioMu         sync.Mutex
	bioIn, bioOut []float32
	probs         []float64
}

// Load reads both networks and the labels from dir. threads is how many
// threads one run may use; no other option is set.
func Load(dir string, threads int) (*Model, error) {
	return LoadModel(dir, ort.Options{Threads: threads})
}

// LoadModel reads both networks and the species list from dir and checks that
// they are the files bird ID expects. An error says in plain words which file
// is missing or wrong and wraps ErrModelFiles.
func LoadModel(dir string, o ort.Options) (m *Model, err error) {
	return LoadWith(dir, Options{Options: o})
}

// LoadWith is LoadModel with the finder's own settings.
func LoadWith(dir string, lo Options) (m *Model, err error) {
	o := lo.Options
	if dir == "" {
		return nil, fileProblem("The folder with the bird ID model files is not set.")
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fileProblem("The bird ID model folder %s does not exist.", dir)
	}
	switch lo.FinderKind {
	case "", FinderYOLOX:
	case FinderYOLO26:
		if lo.FinderModel == "" {
			return nil, fileProblem("A %s bird finder needs its model file to be named.", FinderYOLO26)
		}
	default:
		return nil, fileProblem("There is no kind of bird finder called %q.", lo.FinderKind)
	}
	detPath, clsPath := filepath.Join(dir, DetectorFile), filepath.Join(dir, ClassifierFile)
	// What a message calls the finder file, and where it was looked for.
	detName, detDir := DetectorFile, dir
	if lo.FinderModel != "" {
		detPath, detName, detDir = lo.FinderModel, filepath.Base(lo.FinderModel), filepath.Dir(lo.FinderModel)
	}
	detInfo, err := os.Stat(detPath)
	if err != nil {
		return nil, fileProblem("The bird finder file %s is not in %s.", detName, detDir)
	}
	clsInfo, err := os.Stat(clsPath)
	if err != nil {
		return nil, fileProblem("The bird identifier file %s is not in %s.", ClassifierFile, dir)
	}
	m = &Model{MinScore: BoxMin, detPath: detPath, detOpts: o, yolo26: lo.FinderKind == FinderYOLO26, limit: max(lo.MaxFinders, 1), done: make(chan struct{}), log: lo.Log}
	if lo.FinderThreads > 0 {
		m.detOpts.Threads = lo.FinderThreads
	}
	m.detOpts.CUDA = o.CUDA || lo.FinderCUDA
	o.CUDA = o.CUDA || lo.NamerCUDA
	m.free = make(chan *finder, m.limit)
	// A panic after the first network was made must still free it: nothing
	// else holds it yet.
	defer func() {
		if p := recover(); p != nil {
			m.Close()
			m, err = nil, fileProblem("The bird ID models could not be loaded.")
		}
	}()
	t := time.Now()
	if m.Labels, err = ReadLabels(dir); err != nil {
		return nil, err
	}
	m.LoadLabels = time.Since(t)
	t = time.Now()
	first, err := m.newFinder()
	if err != nil {
		return nil, fileProblemBecause(err, "The bird finder file %s could not be loaded.", detName)
	}
	m.free <- first
	m.made = 1
	session := first.s.(*ort.Session)
	m.CardNote = session.Note
	// Later copies go where the first one went.
	m.onCard.Store(first.card)
	if m.detOpts.CUDA = first.card; first.card {
		m.cardLimit, m.limit = m.limit, 1
	}
	m.LoadDetector = time.Since(t)
	if err := m.checkFinder(session); err != nil {
		m.Close()
		return nil, fileProblemBecause(err, "The bird finder file %s is not the model bird ID expects.", detName)
	}
	t = time.Now()
	if m.embed, err = ort.OpenWarm(clsPath, o, []int64{1, 3, BioSize, BioSize}, ""); err != nil {
		m.Close()
		return nil, fileProblemBecause(err, "The bird identifier file %s could not be loaded.", ClassifierFile)
	}
	m.LoadEmbedder = time.Since(t)
	m.NamerOn = m.embed.Provider
	if m.CardNote == "" {
		m.CardNote = m.embed.Note
	}
	if err := m.embed.CheckNames("pixel_values", "image_embeds"); err != nil {
		m.Close()
		return nil, fileProblemBecause(err, "The bird identifier file %s is not the model bird ID expects.", ClassifierFile)
	}
	// Sizes and times, not a hash: hashing 310 MB would cost seconds at every
	// load, and a replaced model file nearly always changes one of the two.
	m.stamp = fmt.Sprintf("%s-%s-%d@%d-%d@%d", m.Labels.Edition, m.Labels.Sha8,
		detInfo.Size(), detInfo.ModTime().Unix(), clsInfo.Size(), clsInfo.ModTime().Unix())
	if m.yolo26 {
		m.stamp += "-" + FinderYOLO26
	}
	return m, nil
}

// Stamp names the model files a result came from: the species list's edition
// and the start of its hash, then the size and modified time of each network.
// It is computed once, at load.
func (m *Model) Stamp() string { return m.stamp }

// newFinder makes one more copy of the finder network.
func (m *Model) newFinder() (*finder, error) {
	s, err := m.openSession(m.detOpts)
	if err != nil {
		return nil, err
	}
	return &finder{s: s, card: onCard(s)}, nil
}

// Finders says how many copies of the finder network are loaded now.
func (m *Model) Finders() int {
	m.finderMu.Lock()
	defer m.finderMu.Unlock()
	return m.made
}

// borrow gives the caller a finder of its own until give: an idle one, a new
// one while there are fewer than the limit, or else the next one to come
// back.
func (m *Model) borrow(ctx context.Context) (*finder, error) {
	m.finderMu.Lock()
	if m.closed || m.free == nil {
		m.finderMu.Unlock()
		return nil, errClosed
	}
	select {
	case f := <-m.free:
		m.finderMu.Unlock()
		return f, nil
	default:
	}
	if m.made < m.limit {
		// Made with the lock held: it takes a fraction of a second, happens a
		// few times in the life of the program, and so needs no state for "one
		// is being made".
		f, err := m.newFinder()
		if err == nil {
			m.made++
		}
		m.finderMu.Unlock()
		return f, err
	}
	m.finderMu.Unlock()
	select {
	case f := <-m.free:
		return f, nil
	case <-m.done:
		return nil, errClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// give hands a borrowed finder back. free has room for every finder made.
func (m *Model) give(f *finder) { m.free <- f }

// Close frees the networks and lets go of the text matrix. It is safe to
// call twice, and waits for the runs that are going on.
func (m *Model) Close() {
	m.finderMu.Lock()
	n := 0
	if !m.closed {
		m.closed = true
		if m.done != nil {
			close(m.done)
		}
		n = m.made
	}
	m.finderMu.Unlock()
	for range n {
		f := <-m.free
		f.s.Close()
	}
	m.finderMu.Lock()
	if n > 0 {
		m.made = 0
	}
	m.finderMu.Unlock()
	m.bioMu.Lock()
	defer m.bioMu.Unlock()
	if m.embed != nil {
		m.embed.Close()
		m.embed = nil
	}
	if m.Labels != nil {
		m.Labels.Text = nil
	}
	m.bioIn, m.bioOut, m.probs = nil, nil, nil
}

var errClosed = errors.New("birdid: the model is closed")

// checkFinder says whether s has the inputs and outputs of the kind of finder
// that was asked for.
func (m *Model) checkFinder(s *ort.Session) error {
	if !m.yolo26 {
		return s.CheckNames("images", "output")
	}
	if err := s.CheckNames("images", "output0"); err != nil {
		return err
	}
	shape, err := s.OutputShape("output0")
	if err != nil {
		return err
	}
	if _, ok := yolo26Shape(shape); !ok {
		return fmt.Errorf("birdid: the YOLO26 output has shape %v", shape)
	}
	return nil
}

// runFinder runs a borrowed finder on its filled in buffer and decodes its
// answer. r is the scale from the full picture to the finder picture.
func (m *Model) runFinder(ctx context.Context, f *finder, r float64) ([]Detection, error) {
	out, shape, err := m.runSession(ctx, f)
	if err != nil {
		return nil, err
	}
	f.out = out
	if m.yolo26 {
		return DecodeYOLO26(out, shape, r)
	}
	if len(shape) != 3 || shape[1] != yoloxAnchors || shape[2] != yoloxValues {
		return nil, fmt.Errorf("birdid: the bird finder gave an answer of shape %v that bird ID does not understand", shape)
	}
	return DecodeYOLOX(out, r)
}

// Detect runs the bird finder on the picture and returns every detection and
// the best score among them rounded to 4 decimals (-1 when there is none).
// Which detection becomes the picture's box is the caller's business (PickBox).
func (m *Model) Detect(ctx context.Context, img *image.RGBA) (dets []Detection, best float64, err error) {
	f, err := m.borrow(ctx)
	if err != nil {
		return nil, -1, err
	}
	defer m.give(f)
	var r float64
	if m.yolo26 {
		f.in, r = letterboxRGB(img, f.in)
	} else {
		f.in, r = Letterbox(img, f.in)
	}
	if dets, err = m.runFinder(ctx, f, r); err != nil {
		return nil, -1, err
	}
	best = -1
	for _, d := range dets {
		best = math.Max(best, d.Score)
	}
	if best >= 0 {
		best = Round4(best)
	}
	return dets, best, nil
}

// DetectDet runs the bird finder on a frame's finder picture. det is
// core.Frame.Det (640x640, blue green red, the frame at the top left, grey
// elsewhere) and scale is core.Frame.Scale (finder pixel = frame pixel x
// scale), which is what the finder's boxes are divided by. It returns the bird
// boxes in full-frame pixels, best score first, with a score of at least
// MinScore. The boxes are not clipped to the frame: that is the caller's job.
func (m *Model) DetectDet(ctx context.Context, det []byte, scale float64) ([]core.Detection, error) {
	if !(scale > 0) {
		return nil, fmt.Errorf("birdid: the finder picture's scale is %v, it must be above zero", scale)
	}
	f, err := m.borrow(ctx)
	if err != nil {
		return nil, err
	}
	defer m.give(f)
	planes := DetPlanes
	if m.yolo26 {
		planes = DetPlanesRGB
	}
	if f.in, err = planes(det, f.in); err != nil {
		return nil, err
	}
	dets, err := m.runFinder(ctx, f, scale)
	if err != nil {
		return nil, err
	}
	kept := dets[:0]
	for _, d := range dets {
		if d.Score >= m.MinScore {
			kept = append(kept, d)
		}
	}
	return kept, nil
}

// embedCrop runs the classifier on a 224x224 crop and returns its description,
// L2-normalised. The slice is the model's own buffer, valid until the next
// call: copy it to keep it. The caller holds bioMu.
func (m *Model) embedCrop(ctx context.Context, crop *image.RGBA) ([]float32, error) {
	if m.embed == nil {
		return nil, errClosed
	}
	m.bioIn = BioTensor(crop, m.bioIn)
	out, _, err := m.embed.Run(ctx, m.bioIn, []int64{1, 3, BioSize, BioSize}, m.bioOut)
	if err != nil {
		return nil, err
	}
	m.bioOut = out
	if len(out) != m.Labels.Dim {
		return nil, fmt.Errorf("birdid: the bird identifier gave %d values, expected %d", len(out), m.Labels.Dim)
	}
	if err := L2Normalise(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Classify names the bird in box (pixels of img): the square crop around it,
// the classifier, and the zero-shot match against every species, cut to the
// stored top 50. It is the whole-photo path LiferList and LiferCull use.
func (m *Model) Classify(ctx context.Context, img *image.RGBA, box Box) ([]Candidate, error) {
	m.bioMu.Lock()
	defer m.bioMu.Unlock()
	b := img.Bounds()
	crop := Crop224(img, SquareCropRect(box, b.Dx(), b.Dy()))
	emb, err := m.embedCrop(ctx, crop)
	if err != nil {
		return nil, err
	}
	if m.probs, err = ZeroShot(emb, m.Labels.Text, m.Labels.Dim, m.Labels.LogitScale, m.probs); err != nil {
		return nil, err
	}
	return TopK(m.probs, m.Labels.IDs), nil
}

// Embed returns the L2-normalised embedding of the square crop around box
// (pixels of img), the vector Classify compares with the species vectors. The
// slice is the caller's.
func (m *Model) Embed(ctx context.Context, img *image.RGBA, box Box) ([]float32, error) {
	m.bioMu.Lock()
	defer m.bioMu.Unlock()
	b := img.Bounds()
	crop := Crop224(img, SquareCropRect(box, b.Dx(), b.Dy()))
	emb, err := m.embedCrop(ctx, crop)
	if err != nil {
		return nil, err
	}
	return append([]float32(nil), emb...), nil
}

// Named is what NameCrops found for one bird.
type Named struct {
	// Candidates are the top species of the mean over all crops, probability
	// descending (equal ones by id), rounded to 4 decimals.
	Candidates []core.Candidate
	// PerCrop is each crop's own best species and probability, for
	// diagnostics: a crop that disagrees with the rest shows here.
	PerCrop []core.Candidate
	// Embedding is the L2-normalised mean of the crops' descriptions.
	Embedding []float32
	// Took is the time spent in the classifier (not the resizing or matching).
	Took time.Duration
}

// NameCrops names the bird shown in crops. Each crop is a square picture of
// the one bird at any size, already cut around it by the caller with the same
// square rule as SquareCropRect, and opaque. Each is shrunk to 224x224, run
// through the classifier, and matched against the species in allowed (every
// species when allowed is nil) by a softmax over those species only; the
// probability vectors of the crops are then averaged, and the top topN of the
// mean are returned.
func (m *Model) NameCrops(ctx context.Context, crops []*image.RGBA, allowed *Allowed, topN int) (*Named, error) {
	return m.nameCrops(ctx, crops, allowed, nil, topN)
}

// NameCropsPlace is NameCrops for a camera at a place. With no counts answer in
// use (a nil place, or one without a usable counts list) it is exactly
// NameCrops with the place's species list. With one, each crop is matched
// against every species, the probability vectors of the crops are averaged, and
// the mean is then masked, weighted and pooled once with the place's tables,
// exactly as LiferCull does for one photo (see Place.adjust). The averaging
// comes first because the weighting is not linear: weighting each crop and
// averaging after would apply the place twice over for a bird seen in many
// frames, and the result for a single crop would be the same either way.
// PerCrop then shows each crop's best species among the allowed ones, with the
// crop's own unweighted probability.
func (m *Model) NameCropsPlace(ctx context.Context, crops []*image.RGBA, place *Place, topN int) (*Named, error) {
	if !place.Active() {
		return m.nameCrops(ctx, crops, place.Allowed(), nil, topN)
	}
	return m.nameCrops(ctx, crops, nil, place, topN)
}

// nameCrops is the one loop behind NameCrops and NameCropsPlace. place, when
// not nil, takes the place of allowed.
func (m *Model) nameCrops(ctx context.Context, crops []*image.RGBA, allowed *Allowed, place *Place, topN int) (*Named, error) {
	if len(crops) == 0 {
		return nil, errors.New("birdid: no crops to name")
	}
	if topN < 1 {
		return nil, fmt.Errorf("birdid: topN is %d, it must be at least 1", topN)
	}
	for i, c := range crops {
		if c == nil || c.Bounds().Dx() < 1 || c.Bounds().Dy() < 1 {
			return nil, fmt.Errorf("birdid: crop %d is empty", i)
		}
	}
	m.bioMu.Lock()
	defer m.bioMu.Unlock()
	if m.embed == nil {
		return nil, errClosed
	}
	res := &Named{}
	embs := make([][]float32, len(crops))
	probs := make([][]float64, len(crops))
	for i, c := range crops {
		t := time.Now()
		emb, err := m.embedCrop(ctx, Resize224(c))
		res.Took += time.Since(t)
		if err != nil {
			return nil, err
		}
		embs[i] = append([]float32(nil), emb...)
		if place != nil {
			// Every species: the place's mask comes after the average.
			probs[i], err = ZeroShot(emb, m.Labels.Text, m.Labels.Dim, m.Labels.LogitScale, nil)
		} else {
			probs[i], err = ZeroShotMasked(emb, m.Labels.Text, m.Labels.Dim, m.Labels.LogitScale, allowed, nil)
		}
		if err != nil {
			return nil, err
		}
		best := argmax(probs[i])
		if place != nil {
			best = place.bestAllowed(probs[i], m.Labels.IDs)
		}
		if best >= 0 {
			res.PerCrop = append(res.PerCrop, Candidate{ID: m.Labels.IDs[best], P: math.Min(1, Round4(probs[i][best]))})
		}
	}
	mean, err := MeanProbs(probs)
	if err != nil {
		return nil, err
	}
	if place != nil {
		res.Candidates = place.adjust(mean, m.Labels.IDs, topN)
	} else {
		res.Candidates = topCandidates(mean, m.Labels.IDs, topN)
	}
	if res.Embedding, err = meanEmbedding(embs); err != nil {
		return nil, err
	}
	return res, nil
}
