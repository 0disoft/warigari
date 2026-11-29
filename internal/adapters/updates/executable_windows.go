package updates

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func moveExecutable(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(source, target, windows.MOVEFILE_WRITE_THROUGH)
}

func replaceExecutable(target, staged, version string) error {
	// A running Windows executable can be renamed, but its image cannot be replaced.
	previous := target + ".previous-" + version + ".exe"
	if err := moveExecutable(target, previous); err != nil {
		return err
	}
	if err := moveExecutable(staged, target); err != nil {
		if rollback := moveExecutable(previous, target); rollback != nil {
			return errors.Join(err, fmt.Errorf("could not restore the original executable at %s: %w", previous, rollback))
		}
		return err
	}
	return nil
}
