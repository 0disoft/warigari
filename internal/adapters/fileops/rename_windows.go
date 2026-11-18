//go:build windows

package fileops

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"unsafe"
	"warigari/internal/domain"
)

type renameInformation struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [1]uint16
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
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(a.Fd()), ObjectName: name}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &attributes, &status, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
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
	err = windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(size), windows.FileRenameInformation)
	if err == windows.STATUS_OBJECT_NAME_COLLISION {
		return os.ErrExist
	}
	return err
}
