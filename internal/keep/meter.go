package keep

import (
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// meterFor is how long a measured size is used before the folder is read again.
const meterFor = 10 * time.Minute

// Meter measures the picture folder. Reading every file's size takes a while
// when there are many, so the answer is remembered for some minutes.
type Meter struct {
	dir string
	now func() time.Time

	mu   sync.Mutex
	at   time.Time // zero when nothing is remembered
	used int64

	// last guards what Cached reads, so that it never waits for a measurement.
	last      sync.Mutex
	lastAt    time.Time // zero when nothing has been measured yet
	lastUsed  int64
	measuring bool
}

// NewMeter measures the folder dir.
func NewMeter(dir string) *Meter { return &Meter{dir: dir, now: time.Now} }

// Used is how many bytes the pictures in the folder hold (video clips and the
// sounds of heard birds, which are kept beside them and counted by the store,
// are left out); ok is false when the folder cannot be read.
func (m *Meter) Used() (bytes int64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.at.IsZero() && m.now().Sub(m.at) < meterFor {
		return m.used, true
	}
	// The folder itself may be a link to another disk.
	dir, err := filepath.EvalSymlinks(m.dir)
	if err != nil {
		return 0, false
	}
	var sum int64
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil // gone since it was listed, or not ours to read
		}
		if d.Type().IsRegular() && !strings.HasSuffix(p, ".mp4") && !strings.HasSuffix(p, ".mp4.part") &&
			!strings.HasPrefix(d.Name(), "heard-") {
			if st, err := d.Info(); err == nil {
				sum += st.Size()
			}
		}
		return nil
	})
	if err != nil {
		return 0, false
	}
	m.used, m.at = sum, m.now()
	m.last.Lock()
	m.lastUsed, m.lastAt = sum, m.at
	m.last.Unlock()
	return sum, true
}

// Cached is Used without waiting: the size measured last, however old, with ok
// false when there is none yet. When it is old or missing a new measurement is
// started on the side.
func (m *Meter) Cached() (bytes int64, ok bool) {
	m.last.Lock()
	defer m.last.Unlock()
	if !m.measuring && (m.lastAt.IsZero() || m.now().Sub(m.lastAt) >= meterFor) {
		m.measuring = true
		go func() {
			m.Used()
			m.last.Lock()
			m.measuring = false
			m.last.Unlock()
		}()
	}
	return m.lastUsed, !m.lastAt.IsZero()
}

// Forget makes the next Used read the folder again.
func (m *Meter) Forget() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = time.Time{}
}

// FreeAt is how many bytes are free on the disk of the folder dir.
func FreeAt(dir string) (int64, bool) { return free(dir) }

// Free is how many bytes are free on the folder's disk; ok is false where that
// cannot be asked.
func (m *Meter) Free() (int64, bool) { return free(m.dir) }
