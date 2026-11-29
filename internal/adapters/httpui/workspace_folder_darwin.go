package httpui

import (
	"context"
	"os/exec"
)

func selectWorkspaceFolder(ctx context.Context) (string, error) {
	const script = `
try
	return POSIX path of (choose folder)
on error number -128
	return ""
end try
`
	return pickerOutput(exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script), 0)
}
