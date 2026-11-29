//go:build !windows

package httpui

import "os/exec"

func configureRepositoryTerminal(*exec.Cmd) {}
