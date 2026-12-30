package birdid

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// EmbedDim is the width of the classifier's description of a crop (BioCLIP 2
// ViT-L/14), and so of one row of the text matrix. LiferList checks the same
// number (labels.ts EMBED_DIM).
const EmbedDim = 768

// ErrModelFiles is what every error about the model files wraps (a missing
// or wrong file). Its text is meant to be shown to the person as it stands.
var ErrModelFiles = errors.New("the bird ID model files are not usable")

type modelError struct {
	msg   string
	cause error // the technical reason, for a log; never part of msg
}

func (e *modelError) Error() string        { return e.msg }
func (e *modelError) Is(target error) bool { return target == ErrModelFiles }
func (e *modelError) Unwrap() error        { return e.cause }

func fileProblem(format string, args ...any) error {
	return &modelError{msg: fmt.Sprintf(format, args...)}
}

// fileProblemBecause is fileProblem with the technical reason kept beside the
// sentence, not inside it: the sentence is what a person reads.
func fileProblemBecause(cause error, format string, args ...any) error {
	return &modelError{msg: fmt.Sprintf(format, args...), cause: cause}
}

// ValidBirdID reports whether id may be used as a species id: 1 to 64 bytes of
// ASCII letters, digits, '-', '_' and '.'. It is LiferCull's catalog rule.
func ValidBirdID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

var labelsName = regexp.MustCompile(`^bioclip2_labels_([A-Za-z0-9._-]+)\.json$`)

// Labels is the species list and its text matrix.
type Labels struct {
	Edition string
	// Sha8 is the first 8 hex digits of the SHA-256 of the labels file; it is
	// part of the model stamp, so a rebuilt list is told apart from the old one.
	Sha8       string
	Dim        int
	LogitScale float64
	IDs        []string
	Text       []float32 // rows x Dim
}

// ReadLabels loads the one labels file in dir and its text matrix, with the
// checks LiferList's labels.ts makes (dim 768, ids present and unique, the
// matrix exactly rows x dim x 4 bytes, a positive finite logit scale), so a
// wrong file is an error here and never a silent wrong answer.
func ReadLabels(dir string) (*Labels, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fileProblem("The bird ID model folder %s cannot be read.", dir)
	}
	var found []string
	for _, e := range entries {
		if labelsName.MatchString(e.Name()) {
			found = append(found, e.Name())
		}
	}
	switch len(found) {
	case 0:
		return nil, fileProblem("The species list file bioclip2_labels_<edition>.json is not in %s.", dir)
	case 1:
	default:
		return nil, fileProblem("There is more than one species list file (bioclip2_labels_*.json) in %s; keep only one.", dir)
	}
	name := found[0]
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, fileProblem("The species list file %s cannot be read.", name)
	}
	var doc struct {
		Edition    string  `json:"edition"`
		LogitScale float64 `json:"logitScale"`
		Rows       int     `json:"rows"`
		Dim        int     `json:"dim"`
		Entries    []struct {
			ID *string `json:"id"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fileProblem("The species list file %s is not a valid list.", name)
	}
	bad := func(why string) error { return fileProblem("The species list file %s is not usable: %s.", name, why) }
	switch {
	case doc.Edition == "" || doc.Entries == nil:
		return nil, bad("it has no edition or no entries")
	case doc.Dim != EmbedDim:
		return nil, bad(fmt.Sprintf("its dimension is %d, expected %d", doc.Dim, EmbedDim))
	case doc.Rows != len(doc.Entries) || len(doc.Entries) == 0:
		return nil, bad(fmt.Sprintf("it says %d rows but has %d entries", doc.Rows, len(doc.Entries)))
	case math.IsNaN(doc.LogitScale) || math.IsInf(doc.LogitScale, 0) || !(doc.LogitScale > 0):
		return nil, bad("its logit scale is not a number above zero")
	}
	ids := make([]string, len(doc.Entries))
	seen := make(map[string]struct{}, len(ids))
	for i, e := range doc.Entries {
		if e.ID == nil || *e.ID == "" {
			return nil, bad(fmt.Sprintf("entry %d has no id", i))
		}
		if !ValidBirdID(*e.ID) {
			return nil, bad(fmt.Sprintf("entry %d has an id that cannot be stored", i))
		}
		if _, dup := seen[*e.ID]; dup {
			return nil, bad("an id is listed twice")
		}
		seen[*e.ID] = struct{}{}
		ids[i] = *e.ID
	}
	textName := "bioclip2_text_" + doc.Edition + ".f32"
	st, err := os.Stat(filepath.Join(dir, textName))
	if err != nil {
		return nil, fileProblem("The species text file %s is not in %s.", textName, dir)
	}
	if want := int64(len(ids)) * EmbedDim * 4; st.Size() != want {
		return nil, fileProblem("The species text file %s is %d bytes, expected %d.", textName, st.Size(), want)
	}
	bin, err := os.ReadFile(filepath.Join(dir, textName))
	if err != nil || len(bin) != len(ids)*EmbedDim*4 {
		return nil, fileProblem("The species text file %s cannot be read.", textName)
	}
	sum := sha256.Sum256(raw)
	l := &Labels{
		Edition: doc.Edition, Sha8: hex.EncodeToString(sum[:4]), Dim: EmbedDim, LogitScale: doc.LogitScale,
		IDs: ids, Text: make([]float32, len(ids)*EmbedDim),
	}
	for i := range l.Text {
		v := math.Float32frombits(binary.LittleEndian.Uint32(bin[i*4:]))
		// One NaN or Inf would turn every softmax into NaN.
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, fileProblem("The species text file %s has a value that is not a number.", textName)
		}
		l.Text[i] = v
	}
	return l, nil
}

// Allowed is the set of species a bird may be named as: the row numbers of the
// labels, in ascending order. A nil *Allowed means every species.
type Allowed struct {
	rows []int
}

// Len is how many species are allowed.
func (a *Allowed) Len() int { return len(a.rows) }

// Allow builds the species filter for ids (AviList ids, for example the
// species that occur in the user's country). Ids the labels do not know are
// left out and counted once each in the second result; repeats are ignored.
//
// An empty ids list allows nothing, which NameCrops refuses: to allow every
// species pass a nil *Allowed instead.
func (l *Labels) Allow(ids []string) (*Allowed, int) {
	row := make(map[string]int, len(l.IDs))
	for i, id := range l.IDs {
		row[id] = i
	}
	seen := make(map[string]struct{}, len(ids))
	a := &Allowed{}
	unknown := 0
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if r, ok := row[id]; ok {
			a.rows = append(a.rows, r)
		} else {
			unknown++
		}
	}
	slices.Sort(a.rows)
	return a, unknown
}
