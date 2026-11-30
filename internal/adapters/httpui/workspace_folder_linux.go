package httpui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func selectWorkspaceFolder(ctx context.Context, initial string) (string, error) {
	if program, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--directory"}
		if initial != "" {
			args = append(args, "--filename="+strings.TrimRight(initial, "/")+"/")
		}
		return pickerOutput(exec.CommandContext(ctx, program, args...), 1)
	}
	if program, err := exec.LookPath("kdialog"); err == nil {
		args := []string{"--getexistingdirectory"}
		if initial != "" {
			args = append(args, initial)
		}
		return pickerOutput(exec.CommandContext(ctx, program, args...), 1)
	}
	if program, err := exec.LookPath("yad"); err == nil {
		args := []string{"--file", "--directory"}
		if initial != "" {
			args = append(args, "--filename="+strings.TrimRight(initial, "/")+"/")
		}
		return pickerOutput(exec.CommandContext(ctx, program, args...), 1)
	}
	return "", fmt.Errorf("no desktop folder dialog is installed")
}
