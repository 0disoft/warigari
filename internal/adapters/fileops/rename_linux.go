//go:build linux

package fileops

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"warigari/internal/domain"
)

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
	var info unix.Stat_t
	if err = unix.Fstatat(int(a.Fd()), from, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFDIR || fmt.Sprintf("%d:%d", info.Dev, info.Ino) != identity {
		return domain.Fail("PLAN_STALE", "The source changed before the native rename.")
	}
	if err = unix.Renameat2(int(a.Fd()), from, int(b.Fd()), to, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	if err = a.Sync(); err != nil {
		return err
	}
	return b.Sync()
}
