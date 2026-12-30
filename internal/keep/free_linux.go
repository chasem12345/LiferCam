//go:build linux

package keep

import "syscall"

// free is the room left on dir's disk for a program that is not root.
func free(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	// The block counts are in fragments; old file systems give none.
	unit := int64(st.Frsize)
	if unit <= 0 {
		unit = int64(st.Bsize)
	}
	return int64(st.Bavail) * unit, true
}
