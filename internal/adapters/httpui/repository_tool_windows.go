package httpui

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureRepositoryTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
}
