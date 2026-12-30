// Command lcgpu times the models on the processor and on an NVIDIA graphics
// card, and says whether the two give the same answers on the same input. It
// is a bench tool; its results are in the maintainers' measurement notes.
//
//	lcgpu -models DIR [-runs 300] [-namer-runs 200] [-sound FILE,...] video ...
//
// The pictures are frames of the recordings given, one every ten seconds and
// 640 by 360 as a camera's small stream; the namer is given the birds the
// finder finds on them, and the sound model successive windows of -sound. The
// processor is run with the threads the program uses by default. Without the
// GPU build of ONNX Runtime the card's columns are left out.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/ort"
	"lifercam/internal/sound"
)

// warmup is how many runs are made and not timed before the timed ones.
const warmup = 5

func main() {
	models := flag.String("models", "", "folder with the model files; the sound files are in its sound folder")
	runs := flag.Int("runs", 300, "timed runs of the finder and of the sound model")
	namerRuns := flag.Int("namer-runs", 200, "timed runs of the namer")
	audio := flag.String("sound", "", "sound or video files for the sound model, comma separated; empty leaves it out")
	flag.Parse()
	if *models == "" || flag.NArg() == 0 || *runs < 1 || *namerRuns < 1 {
		fmt.Fprintln(os.Stderr, "usage: lcgpu -models DIR [-runs 300] [-namer-runs 200] [-sound FILE,...] video ...")
		os.Exit(2)
	}
	if err := run(context.Background(), *models, *runs, *namerRuns, *audio, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "lcgpu:", err)
		os.Exit(1)
	}
}

// outcome is one model run over all its inputs on one provider.
type outcome struct {
	on, note    string
	load, first time.Duration
	took        []time.Duration
	out         [][]float32
	// cardMB is how much more card memory was in use with the model loaded
	// and run than before; other programs' use moves it too.
	cardMB int
}

// measure loads a model, times it over inputs (taken round and round until
// runs runs are made) and keeps one answer for each input.
func measure(ctx context.Context, path string, o ort.Options, shape []int64, name string, inputs [][]float32, runs int) (*outcome, error) {
	before := cardMemory()
	t := time.Now()
	s, err := ort.NewSession(path, o)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	r := &outcome{on: s.Provider, note: s.Note, load: time.Since(t), out: make([][]float32, len(inputs))}
	one := func(i int) ([]float32, error) {
		var out []float32
		var err error
		if name == "" {
			out, _, err = s.Run(ctx, inputs[i], shape, nil)
		} else {
			out, _, err = s.RunNamed(ctx, inputs[i], shape, name, nil)
		}
		return out, err
	}
	for i := range warmup {
		t = time.Now()
		if _, err := one(i % len(inputs)); err != nil {
			return nil, err
		}
		if i == 0 {
			r.first = time.Since(t)
		}
	}
	for i := range max(runs, len(inputs)) {
		j := i % len(inputs)
		t = time.Now()
		out, err := one(j)
		if err != nil {
			return nil, err
		}
		r.took = append(r.took, time.Since(t))
		r.out[j] = out
	}
	r.cardMB = cardMemory() - before
	return r, nil
}

// both measures a model on the processor and then on the card. The card's
// outcome is nil when the card cannot be used.
func both(ctx context.Context, what, path string, threads int, shape []int64, name string, inputs [][]float32, runs int) (cpu, card *outcome, err error) {
	o := ort.Options{Threads: threads, NoSpin: true}
	if cpu, err = measure(ctx, path, o, shape, name, inputs, runs); err != nil {
		return nil, nil, err
	}
	o.CUDA = true
	if card, err = measure(ctx, path, o, shape, name, inputs, runs); err != nil {
		return nil, nil, err
	}
	fmt.Printf("\n%s: %d inputs, %d timed runs, %d processor thread(s)\n", what, len(inputs), len(cpu.took), threads)
	report(cpu)
	if card.on != ort.OnCard {
		fmt.Println("  " + card.note)
		return cpu, nil, nil
	}
	report(card)
	return cpu, card, nil
}

func report(r *outcome) {
	s := slices.Clone(r.took)
	slices.Sort(s)
	mem := ""
	if r.on == ort.OnCard {
		mem = fmt.Sprintf(", card memory +%d MB", r.cardMB)
	}
	fmt.Printf("  %-13s median %7.1f ms, worst %7.1f ms; load %6.0f ms, first run %6.0f ms%s\n",
		r.on, ms(s[len(s)/2]), ms(s[len(s)-1]), ms(r.load), ms(r.first), mem)
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// cardMemory is the card memory in use in MB, 0 when nvidia-smi cannot say.
func cardMemory() int {
	out, err := exec.Command("nvidia-smi", "--query-gpu=memory.used", "--format=csv,noheader,nounits", "--id=0").Output()
	if err != nil {
		return 0
	}
	var n int
	fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &n) //nolint:errcheck // 0 stands for unknown
	return n
}

// frames reads a recording's frames, one every ten seconds, 640 by 360.
func frames(ctx context.Context, path string) ([]*image.RGBA, error) {
	const w, h = 640, 360
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-i", path, "-an",
		"-vf", "fps=1/10,scale=640:360,format=rgba", "-f", "rawvideo", "pipe:1")
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg could not read %s", path)
	}
	var out []*image.RGBA
	for ; len(raw) >= w*h*4; raw = raw[w*h*4:] {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		copy(img.Pix, raw)
		out = append(out, img)
	}
	return out, nil
}

// windows cuts a file's sound into the model's windows, one after another.
func windows(ctx context.Context, path string, n int) ([][]float32, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-i", path, "-vn",
		"-ac", "1", "-ar", fmt.Sprint(sound.SampleRate), "-f", "s16le", "pipe:1")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	raw := make([]byte, 2*sound.Window)
	var out [][]float32
	for len(out) < n {
		if _, err := io.ReadFull(pipe, raw); err != nil {
			break
		}
		w := make([]float32, sound.Window)
		for i := range w {
			w[i] = float32(int16(uint16(raw[2*i])|uint16(raw[2*i+1])<<8)) / 32768
		}
		sound.Normalise(w)
		out = append(out, w)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no sound came out of %s", path)
	}
	return out, nil
}

func run(ctx context.Context, dir string, runs, namerRuns int, audio string, videos []string) error {
	var pics []*image.RGBA
	for _, v := range videos {
		f, err := frames(ctx, v)
		if err != nil {
			return err
		}
		pics = append(pics, f...)
	}
	if len(pics) == 0 {
		return errors.New("the recordings gave no frames")
	}
	// An even spread of at most as many frames as there are runs.
	if len(pics) > runs {
		spread := make([]*image.RGBA, runs)
		for i := range spread {
			spread[i] = pics[i*len(pics)/runs]
		}
		pics = spread
	}
	if err := finderAndNamer(ctx, dir, runs, namerRuns, pics); err != nil {
		return err
	}
	if audio == "" {
		return nil
	}
	return soundModel(ctx, filepath.Join(dir, "sound"), runs, audio)
}

func finderAndNamer(ctx context.Context, dir string, runs, namerRuns int, pics []*image.RGBA) error {
	inputs := make([][]float32, len(pics))
	scales := make([]float64, len(pics))
	for i, p := range pics {
		inputs[i], scales[i] = birdid.Letterbox(p, nil)
	}
	cpu, card, err := both(ctx, "finder", filepath.Join(dir, birdid.DetectorFile), birdid.DefaultFinderThreads(),
		[]int64{1, 3, birdid.YoloxSize, birdid.YoloxSize}, "", inputs, runs)
	if err != nil {
		return err
	}

	boxes := func(r *outcome, i int) ([]birdid.Detection, error) {
		all, err := birdid.DecodeYOLOX(r.out[i], scales[i])
		return slices.DeleteFunc(all, func(d birdid.Detection) bool { return d.Score < birdid.BoxMin }), err
	}
	var crops [][]float32
	birds, matched, others := 0, 0, 0
	worstIoU, worstScore := 1.0, 0.0
	for i := range pics {
		a, err := boxes(cpu, i)
		if err != nil {
			return err
		}
		if len(a) > 0 && len(crops) < namerRuns {
			b := pics[i].Bounds()
			cut := birdid.CutSquare(pics[i], birdid.SquareCropRect(a[0].Box, b.Dx(), b.Dy()))
			crops = append(crops, birdid.BioTensor(birdid.Resize224(cut), nil))
		}
		if card == nil {
			continue
		}
		c, err := boxes(card, i)
		if err != nil {
			return err
		}
		birds, others = birds+len(a), others+len(c)
		for _, x := range a {
			best, score := 0.0, 0.0
			for _, y := range c {
				if v := iou(x.Box, y.Box); v > best {
					best, score = v, y.Score
				}
			}
			if best >= 0.5 {
				matched++
				worstIoU = min(worstIoU, best)
				worstScore = max(worstScore, math.Abs(x.Score-score))
			}
		}
	}
	if card != nil {
		fmt.Printf("  answers: %d boxes on the processor, %d on the card, %d the same bird; lowest overlap %.4f, largest score difference %.4f\n",
			birds, others, matched, worstIoU, worstScore)
	}
	if len(crops) == 0 {
		fmt.Println("\nnamer: no bird in these recordings")
		return nil
	}

	labels, err := birdid.ReadLabels(dir)
	if err != nil {
		return err
	}
	cpu, card, err = both(ctx, "namer", filepath.Join(dir, birdid.ClassifierFile), birdid.DefaultThreads(),
		[]int64{1, 3, birdid.BioSize, birdid.BioSize}, "", crops, namerRuns)
	if err != nil || card == nil {
		return err
	}
	same := 0
	lowCos, worstP := 1.0, 0.0
	for i := range crops {
		var top [2][]birdid.Candidate
		var emb [2][]float32
		for k, r := range []*outcome{cpu, card} {
			emb[k] = r.out[i]
			if err := birdid.L2Normalise(emb[k]); err != nil {
				return err
			}
			p, err := birdid.ZeroShot(emb[k], labels.Text, labels.Dim, labels.LogitScale, nil)
			if err != nil {
				return err
			}
			top[k] = birdid.TopK(p, labels.IDs)
		}
		if top[0][0].ID == top[1][0].ID {
			same++
			worstP = max(worstP, math.Abs(top[0][0].P-top[1][0].P))
		}
		cos := 0.0
		for j := range emb[0] {
			cos += float64(emb[0][j]) * float64(emb[1][j])
		}
		lowCos = min(lowCos, cos)
	}
	fmt.Printf("  answers: the same first name (of every species) for %d of %d birds; largest difference of its probability %.4f; lowest cosine of the two descriptions %.6f\n",
		same, len(crops), worstP, lowCos)
	return nil
}

func iou(a, b birdid.Box) float64 {
	inter := math.Max(0, math.Min(a[2], b[2])-math.Max(a[0], b[0])) * math.Max(0, math.Min(a[3], b[3])-math.Max(a[1], b[1]))
	return inter / ((a[2]-a[0])*(a[3]-a[1]) + (b[2]-b[0])*(b[3]-b[1]) - inter + 1e-9)
}

func soundModel(ctx context.Context, dir string, runs int, audio string) error {
	labels, err := sound.ReadLabelMap(filepath.Join(dir, sound.LabelFile))
	if err != nil {
		return err
	}
	var wins [][]float32
	for _, f := range strings.Split(audio, ",") {
		if len(wins) >= runs {
			break
		}
		w, err := windows(ctx, f, runs-len(wins))
		if err != nil {
			return err
		}
		wins = append(wins, w...)
	}
	// One thread on the processor, as the program listens.
	cpu, card, err := both(ctx, "sound backbone", filepath.Join(dir, sound.BackboneFile), 1,
		[]int64{1, sound.Window}, "spatial_embedding", wins, runs)
	if err != nil {
		return err
	}
	// The head reads what the backbone made: each provider its own.
	path, shape := filepath.Join(dir, sound.HeadFile), []int64{1, 16, 4, 1536}
	a, b, err := both(ctx, "sound head", path, 1, shape, "label", cpu.out, runs)
	if err != nil || card == nil || b == nil {
		return err
	}
	// Both heads just read the processor's backbone; the answers that matter are
	// those of each provider's own two networks.
	c, err := measure(ctx, path, ort.Options{Threads: 1, NoSpin: true, CUDA: true}, shape, "label", card.out, runs)
	if err != nil {
		return err
	}
	b = c
	same := 0
	worst := 0.0
	for i := range wins {
		x, err := labels.Scores(a.out[i])
		if err != nil {
			return err
		}
		y, err := labels.Scores(b.out[i])
		if err != nil {
			return err
		}
		tx, ty := sound.Top(x, 1), sound.Top(y, 1)
		if tx[0].ID == ty[0].ID {
			same++
		}
		for j := range x {
			worst = max(worst, math.Abs(x[j].P-y[j].P))
		}
	}
	fmt.Printf("  answers: the same first species for %d of %d windows; largest difference of any species' p %.4f\n", same, len(wins), worst)
	return nil
}
