package httpui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func openRepositoryTool(ctx context.Context, tool, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := repositoryToolCommand(runtime.GOOS, tool, directory)
	if cmd == nil {
		return errors.New("the requested desktop application is unavailable")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The interactive application lives beyond the HTTP request.
	go func() { _ = cmd.Wait() }()
	return nil
}

func repositoryToolCommand(platform, tool, directory string) *exec.Cmd {
	switch tool {
	case "terminal":
		switch platform {
		case "windows":
			systemRoot := os.Getenv("SystemRoot")
			if filepath.IsAbs(systemRoot) {
				cmd := exec.Command(filepath.Join(systemRoot, "System32", "cmd.exe"), "/D", "/K")
				cmd.Dir = directory
				configureRepositoryTerminal(cmd)
				return cmd
			}
		case "darwin":
			return exec.Command("/usr/bin/open", "-a", "Terminal", directory)
		case "linux":
			for _, terminal := range []struct{ name, option string }{
				{"gnome-terminal", "--working-directory"},
				{"konsole", "--workdir"},
				{"xfce4-terminal", "--working-directory"},
			} {
				if program, err := exec.LookPath(terminal.name); err == nil {
					return exec.Command(program, terminal.option, directory)
				}
			}
		}
	case "editor":
		switch platform {
		case "windows":
			if program, err := exec.LookPath("Code.exe"); err == nil {
				return exec.Command(program, "--reuse-window", "--", directory)
			}
			for _, folder := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles")} {
				if !filepath.IsAbs(folder) {
					continue
				}
				program := filepath.Join(folder, "Microsoft VS Code", "Code.exe")
				if info, err := os.Stat(program); err == nil && info.Mode().IsRegular() {
					return exec.Command(program, "--reuse-window", "--", directory)
				}
			}
		case "darwin":
			return exec.Command("/usr/bin/open", "-a", "Visual Studio Code", directory)
		case "linux":
			if program, err := exec.LookPath("code"); err == nil {
				return exec.Command(program, "--reuse-window", "--", directory)
			}
		}
	}
	return nil
}
