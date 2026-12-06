package storage

import (
	"fmt"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func historyJournalStamp(root *os.Root, relative string, info fs.FileInfo) string {
	file, err := root.Open(relative)
	if err != nil {
		return ""
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return ""
	}
	// FILE_BASIC_INFO includes ChangeTime, which changes on an in-place edit
	// even when the writer restores LastWriteTime.
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes                      uint32
		_                               uint32
	}
	handle := windows.Handle(file.Fd())
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil || basic.Change == 0 {
		return ""
	}
	var id windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &id); err != nil || (id.FileIndexHigh == 0 && id.FileIndexLow == 0) {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow, basic.Change, basic.Write, actual.Size())
}
