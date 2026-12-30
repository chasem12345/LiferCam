package store

import (
	"os"
	"path/filepath"
)

// Folder is the data folder as the program sees it, written in full.
func (s *Store) Folder() string {
	if abs, err := filepath.Abs(s.dir); err == nil {
		return abs
	}
	return s.dir
}

// DatabaseBytes is the room the database takes, its write-ahead log included.
func (s *Store) DatabaseBytes() int64 {
	var n int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(filepath.Join(s.dir, "lifercam.db"+suffix)); err == nil {
			n += st.Size()
		}
	}
	return n
}
