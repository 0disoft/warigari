//go:build !windows

package httpui

import (
	"context"
	"os/exec"
	"runtime"
	"time"
)

func openFolder(ctx context.Context, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/open", "-a", "Finder", ".")
		cmd.Dir = directory
		return cmd.Run()
	}
	program, err := exec.LookPath("xdg-open")
	if err != nil {
		return err
	}
	cmd := exec.Command(program, ".")
	// The operating system must enter the directory before starting the opener.
	cmd.Dir = directory
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
