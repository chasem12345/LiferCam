// Command lcsound names the birds heard in sound or video files with Perch
// 2.0, or with the second model the bench measures it against (package
// internal/sound). It is a bench tool: the live program listens by itself
// (internal/listen). docs/sound.md says what the numbers mean.
//
//	lcsound -models DIR [-model perch|birdnet3] [-filter CHAIN] [-highpass HZ] [-lowpass HZ] [-denoise 0..3] [-threads N] [-floor 0.5] [-top 5] [-names FILE]
//	        [-places PACK -labels DIR -country US [-state US-OK] -month 12] [-allow FILE] [-quiet PEAK]
//	        [-csv OUT] [-windows OUT.jsonl [-windows-top 5]] file...
//	lcsound -noise [-filter CHAIN] [-highpass HZ] [-lowpass HZ] [-denoise 0..3] file...
//
// Each file is decoded by ffmpeg to 32 kHz mono and read as a stream, so a
// long recording is never held in memory whole.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lifercam/internal/birdid"
	"lifercam/internal/config"
	"lifercam/internal/sound"
	"lifercam/internal/soundfilter"
)

// csvMin is the lowest p written to the -csv file.
const csvMin = 0.1

type options struct {
	models, namesFile, allowFile, csvFile string
	threads, top                          int
	floor, quiet                          float64

	model, filter, windowsFile     string
	places, labels, country, state string
	month, windowsTop              int
	noise                          bool
	// clean is the live program's filter (internal/soundfilter).
	clean config.SoundFilter
}

const usage = "usage: lcsound -models DIR [-model perch|birdnet3] [-filter CHAIN] [-highpass HZ] [-lowpass HZ] [-denoise 0..3] [-threads N] [-floor 0.5] [-top 5] [-names FILE] " +
	"[-places PACK -labels DIR -country CC [-state CC-SS] -month M] [-allow FILE] [-quiet PEAK] [-csv OUT] [-windows OUT.jsonl] file...\n" +
	"       lcsound -noise [-filter CHAIN] [-highpass HZ] [-lowpass HZ] [-denoise 0..3] file..."

func main() {
	var o options
	define(flag.CommandLine, &o)
	flag.Parse()
	if err := o.clean.Check(); err != nil {
		fmt.Fprintln(os.Stderr, "lcsound:", err)
		os.Exit(2)
	}
	if flag.NArg() == 0 || (!o.noise && (o.models == "" || o.floor <= 0 || o.floor > 1 || (o.model != "perch" && o.model != "birdnet3"))) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	do := run
	if o.noise {
		do = func(ctx context.Context, o options, files []string, out io.Writer) error {
			for _, path := range files {
				if err := noise(ctx, path, o.filter, o.clean, out); err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
			}
			return nil
		}
	}
	if err := do(ctx, o, flag.Args(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "lcsound:", err)
		os.Exit(1)
	}
}

// define declares the flags on fs.
func define(fs *flag.FlagSet, o *options) {
	fs.StringVar(&o.models, "models", "", "folder with the sound model files")
	fs.IntVar(&o.threads, "threads", 1, "threads one model run may use")
	fs.Float64Var(&o.floor, "floor", sound.DefaultFloor, "p from which a species counts as heard")
	fs.IntVar(&o.top, "top", 5, "also list each file's N best species, heard or not (0 lists none)")
	fs.StringVar(&o.namesFile, "names", "", "names file (bird_names_v2026.json)")
	fs.StringVar(&o.allowFile, "allow", "", "file of allowed species ids, one a line; all others are dropped")
	fs.Float64Var(&o.quiet, "quiet", 0, "measurement option: skip windows whose peak (0 to 1) is below this; 0 scores all")
	fs.StringVar(&o.csvFile, "csv", "", "write every window's species with p >= 0.1 to this file")
	fs.StringVar(&o.model, "model", "perch", "perch or birdnet3 (BirdNET+ V3.0, Apache-2.0); -models is that model's folder")
	fs.StringVar(&o.filter, "filter", "", "ffmpeg -af chain applied to the sound before it is resampled to 32 kHz mono")
	fs.StringVar(&o.windowsFile, "windows", "", "write every window's best species to this file, one JSON line a window")
	fs.IntVar(&o.windowsTop, "windows-top", 5, "species per window in the -windows file")
	fs.StringVar(&o.places, "places", "", "place pack (places.pack): filter by the place as the live program does")
	fs.StringVar(&o.labels, "labels", "", "with -places: folder of the picture model's labels")
	fs.StringVar(&o.country, "country", "", "with -places: country, for example US")
	fs.StringVar(&o.state, "state", "", "with -places: state, for example US-OK")
	fs.IntVar(&o.month, "month", 0, "with -places: month, 1 to 12")
	fs.BoolVar(&o.noise, "noise", false, "measure each file's noise instead of naming birds")
	fs.IntVar(&o.clean.HighpassHz, "highpass", 0, "the live program's high-pass in Hz, applied before scoring; 0 is off")
	fs.IntVar(&o.clean.LowpassHz, "lowpass", 0, "the live program's low-pass in Hz; 0 is off")
	fs.IntVar(&o.clean.Denoise, "denoise", 0, "the live program's noise removal: 0 off, 1 light, 2 medium, 3 strong")
}

// tool is what the files of one run share.
type tool struct {
	o     options
	model sound.Scorer
	names *birdid.Names
	allow func(string) bool
	rows  *csv.Writer
	// floorFor is a species' own floor by the place, nil without one.
	floorFor func(string) float64
	// unlikely is which species the one-off rule is for, nil without a place.
	unlikely func(string) bool
	windows  *json.Encoder
	out      io.Writer
	took     []time.Duration // every scored window of every file
}

func run(ctx context.Context, o options, files []string, out io.Writer) (err error) {
	begin := time.Now()
	t := &tool{o: o, out: out}
	if o.namesFile != "" {
		if t.names, err = birdid.ReadNames(o.namesFile); err != nil {
			return err
		}
	}
	if o.allowFile != "" {
		ids, err := readAllow(o.allowFile)
		if err != nil {
			return err
		}
		t.allow = func(id string) bool { return ids[id] }
		fmt.Fprintf(out, "allowed species: %d\n", len(ids))
	}
	var edition string
	if o.model == "birdnet3" {
		m, err := sound.LoadV3(o.models, sound.Options{Threads: o.threads})
		if err != nil {
			return err
		}
		defer m.Close()
		t.model, edition = m, m.Labels.Edition
		fmt.Fprintf(out, "model loaded: BirdNET+ V3.0 (Apache-2.0) in %v; %d labels (%s); %d thread(s)\n",
			m.Loaded.Round(time.Millisecond), m.Labels.Labels(), edition, max(o.threads, 1))
	} else {
		m, err := sound.Load(o.models, sound.Options{Threads: o.threads})
		if err != nil {
			return err
		}
		defer m.Close()
		t.model, edition = m, m.Labels.Edition
		fmt.Fprintf(out, "models loaded: backbone %v, head %v; %d labels (%s); %d thread(s)\n",
			m.LoadBackbone.Round(time.Millisecond), m.LoadHead.Round(time.Millisecond), m.Labels.Labels(), edition, max(o.threads, 1))
	}
	place, err := openPlace(o, t.names, edition)
	if err != nil {
		return err
	}
	if place != nil {
		listed := t.allow
		t.allow = func(id string) bool { return (listed == nil || listed(id)) && sound.HeardHere(place, id) }
		t.floorFor = func(id string) float64 { return sound.HeardFloor(place, id) }
		t.unlikely = func(id string) bool { return sound.Unlikely(place, id) }
		fmt.Fprintf(out, "place: %s\n", place.Describe())
	}
	if o.filter != "" {
		fmt.Fprintf(out, "filter: %s\n", o.filter)
	}
	if !o.clean.Off() {
		fmt.Fprintln(out, cleanLine(o.clean))
	}
	if o.windowsFile != "" {
		f, err := os.Create(o.windowsFile)
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		t.windows = json.NewEncoder(w)
		defer func() { err = errors.Join(err, w.Flush(), f.Close()) }()
	}

	if o.csvFile != "" {
		f, err := os.Create(o.csvFile)
		if err != nil {
			return err
		}
		t.rows = csv.NewWriter(f)
		t.rows.Write([]string{"file", "from_s", "peak", "species_id", "common", "scientific", "p"}) //nolint:errcheck // Flush reports it
		defer func() {
			t.rows.Flush()
			err = errors.Join(err, t.rows.Error(), f.Close())
		}()
	}

	failed := 0
	for _, path := range files {
		if err := t.file(ctx, path); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintf(out, "%s: %v\n", path, err)
			failed++
		}
	}
	if len(t.took) > 0 {
		slices.Sort(t.took)
		fmt.Fprintf(out, "\ntime per window: median %v, worst %v over %d windows\n",
			t.took[len(t.took)/2].Round(time.Millisecond), t.took[len(t.took)-1].Round(time.Millisecond), len(t.took))
	}
	fmt.Fprintf(out, "wall time %v; peak memory of this process %s (ffmpeg not counted)\n",
		time.Since(begin).Round(100*time.Millisecond), peakMemory())
	if failed > 0 {
		return fmt.Errorf("%d of %d files failed", failed, len(files))
	}
	return nil
}

// heard is one species in one file.
type heard struct {
	best    float64
	windows int // windows at or above the floor
}

func (t *tool) file(ctx context.Context, path string) error {
	fmt.Fprintf(t.out, "\n%s\n", path)
	species := map[string]*heard{}
	var peaks []float32
	windows, skipped := 0, 0
	var writeErr error
	l := sound.NewListener(t.model, sound.ListenOptions{
		Floor: t.o.floor, Allow: t.allow, FloorFor: t.floorFor, QuietPeak: t.o.quiet,
		OnWindow: func(w sound.WindowResult) {
			windows++
			peaks = append(peaks, w.Peak)
			if t.windows != nil {
				writeErr = errors.Join(writeErr, t.windows.Encode(t.windowLine(path, w)))
			}
			if w.Skipped {
				skipped++
				return
			}
			t.took = append(t.took, w.Took)
			for _, s := range w.Scores {
				h := species[s.ID]
				if h == nil {
					h = &heard{}
					species[s.ID] = h
				}
				h.best = max(h.best, s.P)
				if t.rows != nil && s.P >= csvMin {
					t.rows.Write([]string{path, seconds(w.From), strconv.FormatFloat(float64(w.Peak), 'f', 4, 32), //nolint:errcheck // Flush reports it
						s.ID, t.names.Common(s.ID), t.names.Scientific(s.ID), strconv.FormatFloat(s.P, 'f', 4, 64)})
				}
			}
			// A hit is at or above the floor, and the species' own by the place.
			for _, s := range w.Hits {
				species[s.ID].windows++
			}
		},
	})

	var runs []sound.Run
	total := 0
	err := decode(ctx, path, t.o.filter, cleaned(t.o.clean, func(samples []float32) error {
		total += len(samples)
		closed, err := l.Feed(ctx, samples, time.Time{})
		runs = append(runs, closed...)
		return err
	}))
	if err != nil {
		return err
	}
	closed, err := l.Finish(ctx)
	if err != nil {
		return err
	}
	runs = append(runs, closed...)
	sound.SortRuns(runs)
	// The one-off rule, over the runs in the order they closed (no run is
	// released here: one file is judged in one call).
	(&sound.OneOff{Unlikely: t.unlikely, Window: sound.Duration(sound.ShapeOf(t.model).Window)}).Judge(runs)
	if writeErr != nil {
		return writeErr
	}

	for _, r := range runs {
		held := ""
		if r.Held {
			held = "  (held)"
		}
		fmt.Fprintf(t.out, "  %8s - %-8s  %.3f  %s%s\n", clock(r.From), clock(r.To), r.P, t.label(r.ID), held)
	}
	fmt.Fprintf(t.out, "  summary: %s of sound, %d windows", clock(time.Duration(total)*time.Second/sound.SampleRate), windows)
	if t.o.quiet > 0 {
		fmt.Fprintf(t.out, " (%d below the quiet gate %g, not scored)", skipped, t.o.quiet)
	}
	fmt.Fprintf(t.out, ", %d runs\n", len(runs))
	if len(peaks) > 0 {
		slices.Sort(peaks)
		fmt.Fprintf(t.out, "  window peaks before normalising: lowest %.4f, median %.4f, highest %.4f\n",
			peaks[0], peaks[len(peaks)/2], peaks[len(peaks)-1])
	}

	all := make([]sound.Score, 0, len(species))
	for id, h := range species {
		all = append(all, sound.Score{ID: id, P: h.best})
	}
	all = sound.Top(all, len(all))
	var heardAll []sound.Score
	for _, s := range all {
		if species[s.ID].windows > 0 {
			heardAll = append(heardAll, s)
		}
	}
	fmt.Fprintf(t.out, "  species heard (p >= %g, or the species' own floor by the place): %d\n", t.o.floor, len(heardAll))
	for _, s := range heardAll {
		fmt.Fprintf(t.out, "    best %.3f in %4d windows  %s\n", s.P, species[s.ID].windows, t.label(s.ID))
	}
	if t.unlikely != nil {
		counted := map[string]bool{}
		held := map[string]int{}
		for _, r := range runs {
			if r.Held {
				held[r.ID] += r.Windows
			} else {
				counted[r.ID] = true
			}
		}
		fmt.Fprintf(t.out, "  after the one-off rule: %d species\n", len(counted))
		for _, s := range heardAll {
			if n := held[s.ID]; n > 0 {
				note := "not counted at all"
				if counted[s.ID] {
					note = "counted at other times"
				}
				fmt.Fprintf(t.out, "    held %d window(s), %s: %s\n", n, note, t.label(s.ID))
			}
		}
	}
	if t.o.top > 0 && len(all) > 0 {
		fmt.Fprintf(t.out, "  %d best species by their best window, heard or not:\n", min(t.o.top, len(all)))
		for _, s := range all[:min(t.o.top, len(all))] {
			fmt.Fprintf(t.out, "    %.3f  %s\n", s.P, t.label(s.ID))
		}
	}
	return nil
}

// windowLine is one line of the -windows file.
type windowLine struct {
	File    string       `json:"file"`
	From    float64      `json:"from_s"`
	To      float64      `json:"to_s"`
	Peak    float32      `json:"peak"`
	Ms      float64      `json:"ms"`
	Skipped bool         `json:"skipped,omitempty"`
	Top     []windowBest `json:"top"`
}

type windowBest struct {
	ID    string  `json:"id"`
	Name  string  `json:"name,omitempty"`
	P     float64 `json:"p"`
	Floor float64 `json:"floor"` // what p must reach to count here
}

func (t *tool) windowLine(path string, w sound.WindowResult) windowLine {
	length := time.Duration(sound.ShapeOf(t.model).Window) * time.Second / sound.SampleRate
	line := windowLine{File: path, From: w.From.Seconds(), To: (w.From + length).Seconds(), Peak: w.Peak,
		Ms: float64(w.Took.Microseconds()) / 1000, Skipped: w.Skipped, Top: []windowBest{}}
	for _, s := range sound.Top(w.Scores, t.o.windowsTop) {
		floor := t.o.floor
		if t.floorFor != nil {
			floor = max(floor, t.floorFor(s.ID))
		}
		line.Top = append(line.Top, windowBest{ID: s.ID, Name: t.names.Common(s.ID), P: s.P, Floor: floor})
	}
	return line
}

// label is a species' id and, when the names file has it, its names.
func (t *tool) label(id string) string {
	if c := t.names.Common(id); c != "" {
		return fmt.Sprintf("%s  %s (%s)", id, c, t.names.Scientific(id))
	}
	return id
}

// cleaned puts the live program's filter, with a state of its own, before
// feed.
func cleaned(f config.SoundFilter, feed func([]float32) error) func([]float32) error {
	chain := soundfilter.New(f)
	return func(x []float32) error {
		chain.Apply(x)
		return feed(x)
	}
}

func cleanLine(f config.SoundFilter) string {
	return fmt.Sprintf("sound filter: highpass %d Hz, lowpass %d Hz, denoise %d (0 is off)", f.HighpassHz, f.LowpassHz, f.Denoise)
}

// ffmpegArgs decodes a local file's sound the way LiferList does: 32 kHz,
// mono, 16-bit, to standard output. "file:" keeps a name from being read as
// an address of another kind. A filter chain works on the sound as it is in
// the file, before the resampling.
func ffmpegArgs(path, filter string) []string {
	chain := "aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono"
	if filter != "" {
		chain = filter + "," + chain
	}
	return []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-i", "file:" + path,
		"-vn", "-af", chain,
		"-c:a", "pcm_s16le", "-f", "s16le", "-"}
}

// decode runs ffmpeg on path and hands feed the samples a second at a time.
func decode(ctx context.Context, path, filter string, feed func([]float32) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", ffmpegArgs(path, filter)...)
	var said bytes.Buffer
	cmd.Stderr = &said
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ffmpeg did not start: %w", err)
	}
	buf := make([]byte, 2*sound.SampleRate)
	var samples []float32
	got := false
	var readErr error
	for readErr == nil {
		var n int
		n, readErr = io.ReadFull(pipe, buf)
		if n < 2 {
			continue
		}
		got = true
		samples = sound.FromPCM16(samples[:0], buf[:n])
		if err := feed(samples); err != nil {
			cancel()
			cmd.Wait() //nolint:errcheck // stopped on purpose
			return err
		}
	}
	if err := cmd.Wait(); err != nil {
		lines := strings.Split(strings.TrimSpace(said.String()), "\n")
		return fmt.Errorf("ffmpeg: %w: %s", err, lines[len(lines)-1])
	}
	if readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		return readErr
	}
	if !got {
		return errors.New("no sound in the file")
	}
	return nil
}

// readAllow reads species ids, one a line; blank lines and lines starting
// with # are skipped.
func readAllow(path string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ids := map[string]bool{}
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		id := strings.TrimSpace(sc.Text())
		if id == "" || strings.HasPrefix(id, "#") {
			continue
		}
		if !birdid.ValidBirdID(id) {
			return nil, fmt.Errorf("%s: line %d is not a species id", path, line)
		}
		ids[id] = true
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s holds no species ids", path)
	}
	return ids, nil
}

// clock is a time into a file as m:ss.s.
func clock(d time.Duration) string {
	tenths := d.Round(100*time.Millisecond) / (100 * time.Millisecond)
	return fmt.Sprintf("%d:%02d.%d", tenths/600, tenths/10%60, tenths%10)
}

func seconds(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }

// peakMemory is this process's highest resident memory so far.
func peakMemory() string {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return "unknown"
	}
	for line := range strings.Lines(string(raw)) {
		if v, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				if kb, err := strconv.Atoi(f[0]); err == nil {
					return fmt.Sprintf("%d MB", kb/1024)
				}
			}
		}
	}
	return "unknown"
}
