package fileops

import (
	"os"

	"golang.org/x/sys/unix"
)

func purgeMount(file *os.File) (uint64, error) {
	var stat unix.Stat_t
	err := unix.Fstat(int(file.Fd()), &stat)
	return uint64(stat.Dev), err
}
