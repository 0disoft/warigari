//go:build !windows

package updates

import "os"

func replaceExecutable(target, staged, _ string) error {
	return os.Rename(staged, target)
}
