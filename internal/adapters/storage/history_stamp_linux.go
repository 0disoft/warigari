package storage

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func historyJournalStamp(_ *os.Root, _ string, info fs.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ctim.Sec == 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Ctim.Sec, stat.Ctim.Nsec, info.Size(), info.ModTime().UnixNano())
}
