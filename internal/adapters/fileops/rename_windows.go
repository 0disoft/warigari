//go:build windows

package fileops

import (
	"fmt"
	"os"
	"time"
	"unsafe"
	"warigari/internal/domain"

	"golang.org/x/sys/windows"
)

type renameInformation struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [1]uint16
}

func isWindowsLockStatus(err error) bool {
	return err == windows.STATUS_SHARING_VIOLATION || err == windows.STATUS_ACCESS_DENIED || err == windows.STATUS_FILE_LOCK_CONFLICT
}

func renameExclusive(source *os.Root, from string, target *os.Root, to, identity string) error {
	a, err := source.Open(".")
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := target.Open(".")
	if err != nil {
		return err
	}
	defer b.Close()
	name, err := windows.NewNTUnicodeString(from)
	if err != nil {
		return err
	}
	utf16, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	size := int(unsafe.Offsetof(renameInformation{}.FileName)) + (len(utf16)-1)*2
	buffer := make([]byte, size)
	record := (*renameInformation)(unsafe.Pointer(&buffer[0]))
	record.RootDirectory = windows.Handle(b.Fd())
	record.FileNameLength = uint32((len(utf16) - 1) * 2)
	copy(unsafe.Slice(&record.FileName[0], len(utf16)-1), utf16[:len(utf16)-1])

	backoffs := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 150 * time.Millisecond, 200 * time.Millisecond}
	for attempt := 0; ; attempt++ {
		err = attemptRename(windows.Handle(a.Fd()), name, identity, buffer)
		if err == nil {
			return nil
		}
		if err == windows.STATUS_OBJECT_NAME_COLLISION {
			return os.ErrExist
		}
		if err == windows.STATUS_NOT_SAME_DEVICE {
			return domain.Fail("PRECONDITION_FAILED", "Cross-volume relocation is not supported. Move folders within the same drive or volume.")
		}
		if isWindowsLockStatus(err) {
			if attempt < len(backoffs) {
				time.Sleep(backoffs[attempt])
				continue
			}
			return domain.Fail("PRECONDITION_FAILED", "A file or folder inside the target is open in another application (such as an editor or terminal). Close it and try again.")
		}
		return err
	}
}

func attemptRename(sourceDir windows.Handle, name *windows.NTUnicodeString, identity string, buffer []byte) error {
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: sourceDir, ObjectName: name}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err := windows.NtCreateFile(&handle, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &attributes, &status, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow) != identity {
		return domain.Fail("PLAN_STALE", "The source handle does not match the planned directory.")
	}
	return windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation)
}
