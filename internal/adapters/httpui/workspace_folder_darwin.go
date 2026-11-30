package httpui

import (
	"context"
	"os/exec"
)

func selectWorkspaceFolder(ctx context.Context, initial string) (string, error) {
	const script = `
on run argv
	try
		activate
		if (count of argv) > 0 and item 1 of argv is not "" then
			return POSIX path of (choose folder default location (POSIX file (item 1 of argv)))
		end if
		return POSIX path of (choose folder)
	on error number -128
		return ""
	end try
end run
`
	args := []string{"-e", script}
	if initial != "" {
		args = append(args, initial)
	}
	return pickerOutput(exec.CommandContext(ctx, "/usr/bin/osascript", args...), 0)
}
