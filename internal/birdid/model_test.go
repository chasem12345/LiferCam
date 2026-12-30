package birdid

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---- model files: errors a person will read (no models needed) ----

// fakeModelDir makes a folder shaped like the release's, with files that are
// empty or tiny, enough to reach the check under test.
func fakeModelDir(t *testing.T, rows int) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{DetectorFile, ClassifierFile} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeLabels(t, dir, "v9", EmbedDim, rows, rows, 100, nil)
	return dir
}

// writeLabels writes labels file + matrix; ids nil means r0, r1, ...
func writeLabels(t *testing.T, dir, edition string, dim, declaredRows, rows int, scale float64, ids []string) {
	t.Helper()
	if ids == nil {
		for i := 0; i < rows; i++ {
			ids = append(ids, fmt.Sprintf("r%d", i))
		}
	}
	var ent []map[string]string
	for _, id := range ids {
		ent = append(ent, map[string]string{"id": id})
	}
	doc, _ := json.Marshal(map[string]any{"edition": edition, "logitScale": scale, "rows": declaredRows, "dim": dim, "entries": ent})
	if err := os.WriteFile(filepath.Join(dir, "bioclip2_labels_"+edition+".json"), doc, 0o644); err != nil {
		t.Fatal(err)
	}
	mat := make([]byte, len(ids)*EmbedDim*4)
	for i := 0; i < len(mat)/4; i++ {
		binary.LittleEndian.PutUint32(mat[i*4:], math.Float32bits(0.01))
	}
	if err := os.WriteFile(filepath.Join(dir, "bioclip2_text_"+edition+".f32"), mat, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadModelErrorsAreWords(t *testing.T) {
	tmp := t.TempDir()
	cases := []struct {
		name   string
		dir    func(t *testing.T) string
		expect string
	}{
		{"no folder set", func(t *testing.T) string { return "" }, "is not set"},
		{"folder missing", func(t *testing.T) string { return filepath.Join(tmp, "nope") }, "does not exist"},
		{"empty folder", func(t *testing.T) string { return t.TempDir() }, "The bird finder file yolox_s.onnx is not in"},
		{"classifier missing", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			os.Remove(filepath.Join(d, ClassifierFile))
			return d
		}, "The bird identifier file bioclip2_vision_int8.onnx is not in"},
		{"labels missing", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			os.Remove(filepath.Join(d, "bioclip2_labels_v9.json"))
			return d
		}, "The species list file bioclip2_labels_<edition>.json is not in"},
		{"two labels files", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v8", EmbedDim, 3, 3, 100, nil)
			return d
		}, "more than one species list"},
		{"wrong dimension", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", 512, 3, 3, 100, nil)
			return d
		}, "dimension is 512"},
		{"rows disagree", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", EmbedDim, 4, 3, 100, nil)
			return d
		}, "says 4 rows but has 3"},
		{"repeated id", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", EmbedDim, 3, 3, 100, []string{"a", "b", "a"})
			return d
		}, "listed twice"},
		{"empty id", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", EmbedDim, 3, 3, 100, []string{"a", "", "c"})
			return d
		}, "entry 1 has no id"},
		{"id that cannot be stored", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", EmbedDim, 3, 3, 100, []string{"a", "has space", "c"})
			return d
		}, "entry 1 has an id that cannot be stored"},
		{"bad scale", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			writeLabels(t, d, "v9", EmbedDim, 3, 3, 0, nil)
			return d
		}, "logit scale"},
		{"matrix wrong size", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			os.WriteFile(filepath.Join(d, "bioclip2_text_v9.f32"), make([]byte, 100), 0o644)
			return d
		}, "is 100 bytes, expected"},
		{"matrix missing", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			os.Remove(filepath.Join(d, "bioclip2_text_v9.f32"))
			return d
		}, "species text file bioclip2_text_v9.f32 is not in"},
		{"labels not json", func(t *testing.T) string {
			d := fakeModelDir(t, 3)
			os.WriteFile(filepath.Join(d, "bioclip2_labels_v9.json"), []byte("{"), 0o644)
			return d
		}, "not a valid list"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := LoadModel(c.dir(t), DefaultOptions())
			if err == nil || !strings.Contains(err.Error(), c.expect) {
				t.Fatalf("error %v, want text containing %q", err, c.expect)
			}
			if !errors.Is(err, ErrModelFiles) {
				t.Fatalf("%v does not wrap ErrModelFiles", err)
			}
			if strings.Contains(strings.ToLower(err.Error()), " ai ") {
				t.Fatalf("user text says AI: %v", err)
			}
		})
	}
	// A good labels file reads, with the hash of the file in its stamp part.
	l, err := ReadLabels(fakeModelDir(t, 3))
	if err != nil || l.Edition != "v9" || len(l.IDs) != 3 || len(l.Sha8) != 8 || len(l.Text) != 3*EmbedDim {
		t.Fatalf("%+v %v", l, err)
	}
}

// A model file that is not a model gives a sentence a person can read: the
// file's name, no ONNX Runtime text. The technical reason is kept beside it.
func TestLoadModelBadFileSentenceHasNoRuntimeText(t *testing.T) {
	_, err := LoadModel(fakeModelDir(t, 3), DefaultOptions())
	if err == nil {
		t.Fatal("a one-byte model file loaded")
	}
	if !errors.Is(err, ErrModelFiles) {
		t.Fatalf("not a model-file error: %v", err)
	}
	if got, want := err.Error(), "The bird finder file "+DetectorFile+" could not be loaded."; got != want {
		t.Fatalf("sentence %q, want %q", got, want)
	}
	if errors.Unwrap(err) == nil {
		t.Fatal("the technical reason was not kept")
	}
}
