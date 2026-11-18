//go:build !windows

package discovery

import (
	"fmt"
	"os"
	"syscall"
)

func Identity(value string) (string, error) {
	info, err := os.Stat(value)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("unsupported directory identity")
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
