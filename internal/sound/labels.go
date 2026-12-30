package sound

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
)

// taxonID is the shape of a species id in the label map.
var taxonID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// maxTargets is the most species one label feeds, its own included.
const maxTargets = 2

// LabelMap says which species each output of the head means
// (perch-avilist.json). Several labels can mean one species, and one label
// can mean two: a class of the model that AviList has since split carries the
// other species in `also`.
type LabelMap struct {
	Edition string
	MapSha8 string

	species []string // every species, in the order first met
	targets [][]int  // per head output: indexes into species; empty when unmapped
}

// Labels is how many outputs the head must have.
func (m *LabelMap) Labels() int { return len(m.targets) }

// Species is how many different species the map names.
func (m *LabelMap) Species() int { return len(m.species) }

// ReadLabelMap reads and checks a label map file.
func ReadLabelMap(path string) (*LabelMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sound: the label map %s cannot be read: %w", path, err)
	}
	m, err := ParseLabelMap(raw)
	if err != nil {
		return nil, fmt.Errorf("sound: the label map %s: %w", path, err)
	}
	return m, nil
}

// ParseLabelMap checks the shape, the ids and the hash of the labels.
func ParseLabelMap(raw []byte) (*LabelMap, error) {
	var doc struct {
		Edition string          `json:"edition"`
		MapSha8 string          `json:"mapSha8"`
		Labels  json.RawMessage `json:"labels"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("not valid: %w", err)
	}
	var labels []struct {
		ID   *string  `json:"id"`
		Also []string `json:"also"`
	}
	if err := json.Unmarshal(doc.Labels, &labels); err != nil || doc.Edition == "" || len(labels) == 0 {
		return nil, fmt.Errorf("not a label map")
	}
	// The hash is of the labels as compact JSON, which is what the file's
	// generator hashed: it catches a map edited by hand or cut short.
	var compact bytes.Buffer
	if err := json.Compact(&compact, doc.Labels); err != nil {
		return nil, fmt.Errorf("not valid: %w", err)
	}
	sum := sha256.Sum256(compact.Bytes())
	if got := hex.EncodeToString(sum[:4]); got != doc.MapSha8 {
		return nil, fmt.Errorf("mapSha8 %q does not match its labels (%s)", doc.MapSha8, got)
	}

	m := &LabelMap{Edition: doc.Edition, MapSha8: doc.MapSha8, targets: make([][]int, len(labels))}
	index := map[string]int{}
	for j, l := range labels {
		if l.ID == nil {
			if l.Also != nil {
				return nil, fmt.Errorf("label %d has also without id", j)
			}
			continue // not in this edition: the position still counts
		}
		if l.Also != nil && (len(l.Also) == 0 || len(l.Also) > maxTargets-1) {
			return nil, fmt.Errorf("label %d has a bad also list", j)
		}
		seen := map[string]bool{}
		for _, id := range append([]string{*l.ID}, l.Also...) {
			if !taxonID.MatchString(id) || seen[id] {
				return nil, fmt.Errorf("label %d has a bad or repeated species id", j)
			}
			seen[id] = true
			k, ok := index[id]
			if !ok {
				k = len(m.species)
				index[id] = k
				m.species = append(m.species, id)
			}
			m.targets[j] = append(m.targets[j], k)
		}
	}
	return m, nil
}

// CheckWidth reports an error unless a head with width outputs fits the map.
// A head of another width would shift every label.
func (m *LabelMap) CheckWidth(width int) error {
	if width != len(m.targets) {
		return fmt.Errorf("sound: the head has %d outputs and the label map %d labels", width, len(m.targets))
	}
	return nil
}

// Scores calibrates the head's logits and folds them into one p per species,
// the best of the labels that mean it. The result is in the map's order.
func (m *LabelMap) Scores(logits []float32) ([]Score, error) {
	return m.fold(logits, Calibrate)
}

// Probabilities is Scores for a model whose outputs are probabilities already:
// no calibration, only the fold into one p per species.
func (m *LabelMap) Probabilities(ps []float32) ([]Score, error) {
	return m.fold(ps, func(p float32) float64 { return float64(p) })
}

func (m *LabelMap) fold(values []float32, prob func(float32) float64) ([]Score, error) {
	if err := m.CheckWidth(len(values)); err != nil {
		return nil, err
	}
	out := make([]Score, len(m.species))
	for k, id := range m.species {
		out[k].ID = id
	}
	for j, ks := range m.targets {
		if len(ks) == 0 {
			continue
		}
		p := prob(values[j])
		for _, k := range ks {
			out[k].P = max(out[k].P, p)
		}
	}
	return out, nil
}
