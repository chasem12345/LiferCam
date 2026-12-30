package birdid

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestReadLabelsRefusesNaNAndInf(t *testing.T) {
	for name, v := range map[string]float32{"NaN": float32(math.NaN()), "+Inf": float32(math.Inf(1)), "-Inf": float32(math.Inf(-1))} {
		t.Run(name, func(t *testing.T) {
			dir := fakeModelDir(t, 3)
			p := filepath.Join(dir, "bioclip2_text_v9.f32")
			mat, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			binary.LittleEndian.PutUint32(mat[(EmbedDim+7)*4:], math.Float32bits(v))
			if err := os.WriteFile(p, mat, 0o644); err != nil {
				t.Fatal(err)
			}
			if l, err := ReadLabels(dir); err == nil {
				t.Fatalf("accepted a matrix with %s: %+v", name, l)
			}
		})
	}
	if _, err := ReadLabels(fakeModelDir(t, 3)); err != nil {
		t.Fatalf("good labels refused: %v", err)
	}
}
