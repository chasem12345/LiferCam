package ort

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The smallest model ONNX Runtime will load, written by hand in ONNX's wire
// form so that these tests need no model file: one Relu of four floats from
// "in" to "out".

// field is one length-delimited field; number is one whole number.
func field(n int, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	return append(varint(uint64(n)<<3|2), append(varint(uint64(len(body))), body...)...)
}

func number(n int, v uint64) []byte { return append(varint(uint64(n)<<3), varint(v)...) }

func varint(v uint64) []byte {
	var out []byte
	for ; v >= 0x80; v >>= 7 {
		out = append(out, byte(v)|0x80)
	}
	return append(out, byte(v))
}

func tinyModel(t *testing.T) string {
	t.Helper()
	text := func(n int, s string) []byte { return field(n, []byte(s)) }
	// ValueInfo: a name and a float tensor of shape [4].
	value := func(n int, name string) []byte {
		shape := field(2, field(1, number(1, 4)))
		return field(n, text(1, name), field(2, field(1, number(1, 1), shape)))
	}
	graph := field(7,
		field(1, text(1, "in"), text(2, "out"), text(4, "Relu")),
		text(2, "tiny"),
		value(11, "in"),
		value(12, "out"))
	model := append(number(1, 8), field(8, text(1, ""), number(2, 13))...)
	path := filepath.Join(t.TempDir(), "tiny.onnx")
	if err := os.WriteFile(path, append(model, graph...), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runTiny(t *testing.T, s *Session) {
	t.Helper()
	out, _, err := s.Run(context.Background(), []float32{-1, 0, 2, 3}, []int64{4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 || out[0] != 0 || out[2] != 2 || out[3] != 3 {
		t.Fatalf("Relu gave %v", out)
	}
}

func TestASessionNotAskedForTheCardRunsOnTheProcessorAndSaysNothing(t *testing.T) {
	s, err := NewSession(tinyModel(t), Options{Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Provider != OnProcessor || s.Note != "" {
		t.Fatalf("on %q with the note %q", s.Provider, s.Note)
	}
	runTiny(t, s)
}

// With the processor-only library, or with no card in sight, asking for the
// card never stops the program.
func TestAskingForACardThatIsNotThereFallsBackToTheProcessorAndSaysWhy(t *testing.T) {
	for name, open := range map[string]func(string, Options) (*Session, error){
		"NewSession": NewSession,
		"OpenWarm": func(p string, o Options) (*Session, error) {
			return OpenWarm(p, o, []int64{4}, "")
		},
	} {
		s, err := open(tinyModel(t), Options{Threads: 1, CUDA: true})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.Provider == OnCard {
			s.Close()
			t.Skip("this build and this computer have a card")
		}
		if s.Provider != OnProcessor || !strings.HasPrefix(s.Note, "the graphics card cannot be used") || strings.Contains(s.Note, "\n") {
			t.Fatalf("%s: on %q with the note %q", name, s.Provider, s.Note)
		}
		t.Log(s.Note)
		runTiny(t, s)
		s.Close()
	}
}

func TestAFileThatIsNoModelIsStillAnErrorWhenTheCardIsAskedFor(t *testing.T) {
	junk := filepath.Join(t.TempDir(), "junk.onnx")
	if err := os.WriteFile(junk, []byte("not a model"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := NewSession(junk, Options{Threads: 1, CUDA: true}); err == nil {
		s.Close()
		t.Fatal("a junk file gave a session")
	}
}

// LIFERCAM_GPU_ORT names the folder of the GPU build of ONNX Runtime that this
// test binary was built and is run against (docs/load.md).
func TestTheRealCardRunsASession(t *testing.T) {
	if os.Getenv("LIFERCAM_GPU_ORT") == "" {
		t.Skip("LIFERCAM_GPU_ORT is not set")
	}
	s, err := OpenWarm(tinyModel(t), Options{Threads: 1, CUDA: true}, []int64{4}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Provider != OnCard || s.Note != "" {
		t.Fatalf("on %q with the note %q", s.Provider, s.Note)
	}
	runTiny(t, s)

	// A first run that fails on the card leaves a session on the processor.
	f, err := OpenWarm(tinyModel(t), Options{Threads: 1, CUDA: true}, []int64{4}, "no such output")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Provider != OnProcessor || f.Note == "" {
		t.Fatalf("after a failed first run: on %q with the note %q", f.Provider, f.Note)
	}
	runTiny(t, f)
}
