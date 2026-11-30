//go:build !windows

package updates

import "os"

// CleanupPreviousExecutables is a no-op on platforms that replace running binaries in place.
func CleanupPreviousExecutables() {}

func replaceExecutable(target, staged, _ string) error {
	return os.Rename(staged, target)
}
