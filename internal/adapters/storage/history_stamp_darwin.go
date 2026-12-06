package storage

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func historyJournalStamp(_ *os.Root, _ string, info fs.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ctimespec.Sec == 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Ctimespec.Sec, stat.Ctimespec.Nsec, info.Size(), info.ModTime().UnixNano())
}
