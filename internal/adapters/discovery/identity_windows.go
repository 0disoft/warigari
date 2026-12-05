//go:build windows

package discovery

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

func Identity(value string) (string, error) {
	file, err := os.Open(value)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return FileIdentity(file)
}

func FileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
