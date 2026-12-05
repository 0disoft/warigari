package fileops

import (
	"os"

	"golang.org/x/sys/windows"
)

func purgeMount(file *os.File) (uint64, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info)
	return uint64(info.VolumeSerialNumber), err
}
