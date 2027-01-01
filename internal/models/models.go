// Package models knows which model files LiferCam reads, and fetches the ones
// that are missing.
//
// What is trusted is the manifest built into the program (manifest.json): every
// file with its size and checksum, and which download it comes in. A file that
// does not match it is never put in place, wherever it was downloaded from.
//
// tools/release/models.sh writes manifest.json when it makes the files of a
// models release, so the two always agree.
package models

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed manifest.json
var builtIn []byte

// The parts of the models. Pictures are needed to watch at all; sound only when
// the cameras are listened to.
const (
	Images = "images"
	Sound  = "sound"
)

// The kinds of download.
const (
	Plain = "file"   // the file itself
	Tar   = "tar"    // a tar of several files
	TarGz = "tar.gz" // the same, gzipped
)

// The places a download comes from.
const (
	FromUpstream = "upstream" // its own publisher; LiferCam does not re-host it
	FromRelease  = "release"  // LiferCam's models release
)

// Download is one thing fetched over the network.
type Download struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	From   string `json:"from"`
	URL    string `json:"url"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// File is one file of the models folder.
type File struct {
	// Path is where it goes in the models folder, with "/".
	Path   string `json:"path"`
	Part   string `json:"part"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	// Download is the Name of the download it comes in.
	Download string `json:"download"`
	// Needed says the program reads it. The others are licences and notices,
	// which come along with a download and start none by themselves.
	Needed bool `json:"needed"`
}

// Manifest is every file of one edition of the models.
type Manifest struct {
	Edition   string     `json:"edition"`
	Downloads []Download `json:"downloads"`
	Files     []File     `json:"files"`
}

// BuiltIn is the manifest this build of the program trusts.
func BuiltIn() (*Manifest, error) { return Parse(builtIn) }

// Parse reads a manifest and refuses one that is not well formed.
func Parse(raw []byte) (*Manifest, error) {
	m := &Manifest{}
	if err := json.Unmarshal(raw, m); err != nil {
		return nil, fmt.Errorf("models: the manifest is not valid: %w", err)
	}
	if err := m.check(); err != nil {
		return nil, fmt.Errorf("models: the manifest is not valid: %w", err)
	}
	return m, nil
}

func sum(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}

func (m *Manifest) check() error {
	if m.Edition == "" || len(m.Files) == 0 {
		return errors.New("no edition or no files")
	}
	names := map[string]Download{}
	for _, d := range m.Downloads {
		if _, twice := names[d.Name]; twice || d.Name == "" || d.Name != path.Base(d.Name) {
			return fmt.Errorf("the download name %q", d.Name)
		}
		if d.Bytes <= 0 || !sum(d.SHA256) || d.URL == "" {
			return fmt.Errorf("the download %s has no size, checksum or address", d.Name)
		}
		if d.Kind != Plain && d.Kind != Tar && d.Kind != TarGz {
			return fmt.Errorf("the download %s is of no known kind", d.Name)
		}
		if d.From != FromUpstream && d.From != FromRelease {
			return fmt.Errorf("the download %s comes from nowhere known", d.Name)
		}
		names[d.Name] = d
	}
	seen, used := map[string]bool{}, map[string]int{}
	for _, f := range m.Files {
		if !fs.ValidPath(f.Path) || f.Path == "." || strings.ContainsAny(f.Path, `\:`) || seen[f.Path] {
			return fmt.Errorf("the file path %q", f.Path)
		}
		seen[f.Path] = true
		if f.Bytes <= 0 || !sum(f.SHA256) {
			return fmt.Errorf("the file %s has no size or checksum", f.Path)
		}
		if f.Part != Images && f.Part != Sound {
			return fmt.Errorf("the file %s is of no known part", f.Path)
		}
		d, ok := names[f.Download]
		if !ok {
			return fmt.Errorf("the file %s comes in no download", f.Path)
		}
		used[d.Name]++
		if d.Kind == Plain && (used[d.Name] > 1 || d.Bytes != f.Bytes || d.SHA256 != f.SHA256) {
			return fmt.Errorf("the download %s is not its one file", d.Name)
		}
	}
	for name := range names {
		if used[name] == 0 {
			return fmt.Errorf("the download %s holds no file", name)
		}
	}
	return nil
}

// Needed are the files of one part the program reads, without those in skip
// (paths as in the manifest): the ones the settings take from elsewhere.
func (m *Manifest) Needed(part string, skip map[string]bool) []File {
	var out []File
	for _, f := range m.Files {
		if f.Needed && f.Part == part && !skip[f.Path] {
			out = append(out, f)
		}
	}
	return out
}

func at(dir string, f File) string { return filepath.Join(dir, filepath.FromSlash(f.Path)) }

// Absent are those of files that are not in dir at all.
func Absent(dir string, files []File) []File {
	return slices.DeleteFunc(slices.Clone(files), func(f File) bool {
		st, err := os.Stat(at(dir, f))
		return err == nil && st.Mode().IsRegular()
	})
}

// Wrong are those of files that are not in dir with the right size. Only sizes
// are looked at, which takes no time: it is what is done on every start.
func Wrong(dir string, files []File) []File {
	return slices.DeleteFunc(slices.Clone(files), func(f File) bool {
		st, err := os.Stat(at(dir, f))
		return err == nil && st.Mode().IsRegular() && st.Size() == f.Bytes
	})
}

// Different are those of files that are not in dir with the right size and
// checksum. It reads every byte.
func Different(dir string, files []File) []File {
	return slices.DeleteFunc(slices.Clone(files), func(f File) bool { return matches(at(dir, f), f) })
}

// matches says whether the file at p is exactly f.
func matches(p string, f File) bool {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() != f.Bytes {
		return false
	}
	r, err := os.Open(p)
	if err != nil {
		return false
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == f.SHA256
}

// Names are the files' paths, for a message.
func Names(files []File) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Path
	}
	return strings.Join(names, ", ")
}
