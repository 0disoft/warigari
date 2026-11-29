package httpui

import (
	"context"
	"fmt"
	"os/exec"
)

func selectWorkspaceFolder(ctx context.Context) (string, error) {
	if program, err := exec.LookPath("zenity"); err == nil {
		return pickerOutput(exec.CommandContext(ctx, program, "--file-selection", "--directory"), 1)
	}
	if program, err := exec.LookPath("kdialog"); err == nil {
		return pickerOutput(exec.CommandContext(ctx, program, "--getexistingdirectory"), 1)
	}
	return "", fmt.Errorf("no desktop folder dialog is installed")
}
