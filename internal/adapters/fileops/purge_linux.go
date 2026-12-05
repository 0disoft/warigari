package fileops

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func purgeMount(file *os.File) (uint64, error) {
	var stat unix.Statx_t
	err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &stat)
	if err == nil && stat.Mask&unix.STATX_MNT_ID == 0 {
		err = errors.New("mount identifier is unavailable")
	}
	return stat.Mnt_id, err
}
