//go:build !windows

package storage

import (
	"errors"
	"golang.org/x/sys/unix"
)

func workspaceFolderWriteAccess(path string) string {
	err := unix.Access(path, unix.W_OK|unix.X_OK)
	if err == nil {
		return "writable"
	}
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EROFS) {
		return "not-writable"
	}
	return "unverified"
}
