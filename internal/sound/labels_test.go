package sound

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// mapFile wraps compact labels as a label map file with the right hash.
func mapFile(labels string) []byte {
	sum := sha256.Sum256([]byte(labels))
	return fmt.Appendf(nil, `{"edition":"v1","mapSha8":"%x","labels":%s}`, sum[:4], labels)
}

func TestABadLabelMapIsRefused(t *testing.T) {
	for name, raw := range map[string][]byte{
		"not json":        []byte("x"),
		"no labels":       mapFile(`[]`),
		"wrong hash":      []byte(`{"edition":"v1","mapSha8":"00000000","labels":[{"id":"a"}]}`),
		"bad id":          mapFile(`[{"id":"a b"}]`),
		"also without id": mapFile(`[{"id":null,"also":["a"]}]`),
		"empty also":      mapFile(`[{"id":"a","also":[]}]`),
		"two also":        mapFile(`[{"id":"a","also":["b","c"]}]`),
		"repeated":        mapFile(`[{"id":"a","also":["a"]}]`),
	} {
		if _, err := ParseLabelMap(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAHeadOfAnotherWidthThanTheMapIsAnError(t *testing.T) {
	m := five(t)
	if err := m.CheckWidth(5); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckWidth(6); err == nil {
		t.Error("a wider head was accepted")
	}
	if _, err := m.Scores(make([]float32, 4)); err == nil {
		t.Error("too few logits were scored")
	}
}

func TestTopIsBestFirstWithTiesById(t *testing.T) {
	in := []Score{{"b", 0.5}, {"c", 0.1}, {"a", 0.5}}
	got := Top(in, 2)
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" || in[0].ID != "b" {
		t.Fatalf("%v (input %v)", got, in)
	}
	if Top(in, 0) != nil || len(Top(in, 9)) != 3 {
		t.Error("bad counts")
	}
}
