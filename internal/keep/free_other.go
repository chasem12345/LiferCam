//go:build !linux

package keep

// free is only known on Linux, where the program runs.
func free(string) (int64, bool) { return 0, false }
