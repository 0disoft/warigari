//go:build !windows

package httpui

import (
	"context"
	"os/exec"
	"runtime"
	"time"
)

func openFolder(ctx context.Context, directory string) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	program := "xdg-open"
	args := []string{"."}
	if runtime.GOOS == "darwin" {
		program = "/usr/bin/open"
		args = []string{"-a", "Finder", "."}
	}
	cmd := exec.CommandContext(ctx, program, args...)
	// The operating system must enter the directory before starting the opener.
	cmd.Dir = directory
	return cmd.Run()
}
