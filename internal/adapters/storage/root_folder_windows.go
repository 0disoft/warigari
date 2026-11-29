package storage

import (
	"errors"
	"golang.org/x/sys/windows"
)

func workspaceFolderWriteAccess(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "unverified"
	}
	// For directories these rights mean FILE_ADD_FILE and FILE_ADD_SUBDIRECTORY.
	handle, err := windows.CreateFile(name, windows.FILE_WRITE_DATA|windows.FILE_APPEND_DATA,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
		return "writable"
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_WRITE_PROTECT) {
		return "not-writable"
	}
	return "unverified"
}
