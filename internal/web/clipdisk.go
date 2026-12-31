package web

// Looking at the clip folder without waiting on it for long: a network share
// that is down can hang whoever asks, and /status.json is what the health
// check waits for.

import (
	"sync"
	"time"

	"lifercam/internal/keep"
	"lifercam/internal/store"
)

const clipDiskWait = time.Second

type clipLook struct {
	dir   string
	done  chan struct{}
	free  *int64 // nil where it cannot be asked
	there bool
}

type clipDisk struct {
	mu   sync.Mutex
	last *clipLook
}

// look says whether the clip folder dir can be reached, and the room left in
// it. A folder that does not answer in time is not reached; no second question
// is put to it while the first one hangs.
func (c *clipDisk) look(dir string) (free *int64, there bool) {
	c.mu.Lock()
	l := c.last
	fresh := l == nil || l.dir != dir
	if !fresh {
		select {
		case <-l.done:
			fresh = true
		default:
		}
	}
	if fresh {
		l = &clipLook{dir: dir, done: make(chan struct{})}
		c.last = l
		go func() {
			defer close(l.done)
			if store.ClipFolderThere(l.dir) != nil {
				return
			}
			l.there = true
			if n, ok := keep.FreeAt(l.dir); ok {
				l.free = &n
			}
		}()
	}
	c.mu.Unlock()
	select {
	case <-l.done:
		return l.free, l.there
	case <-time.After(clipDiskWait):
		return nil, false
	}
}
