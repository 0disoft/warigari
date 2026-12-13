package httpui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type ToolOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
}

type ToolPreferences struct {
	Terminal string `json:"terminal"`
	Editor   string `json:"editor"`
}

type ToolPreferencesView struct {
	Terminal  string       `json:"terminal"`
	Editor    string       `json:"editor"`
	Terminals []ToolOption `json:"terminals"`
	Editors   []ToolOption `json:"editors"`
}

type toolSpec struct {
	id    string
	label string
	build func(directory string) *exec.Cmd
}

func defaultToolPreferences() ToolPreferences {
	return ToolPreferences{Terminal: "auto", Editor: "auto"}
}

func openRepositoryToolWithPreference(ctx context.Context, tool, preferred, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := repositoryToolCommandWithPreference(runtime.GOOS, tool, preferred, directory)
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

func openRepositoryTool(ctx context.Context, tool, directory string) error {
	return openRepositoryToolWithPreference(ctx, tool, "auto", directory)
}

func repositoryToolCommand(platform, tool, directory string) *exec.Cmd {
	return repositoryToolCommandWithPreference(platform, tool, "auto", directory)
}

func repositoryToolCommandWithPreference(platform, tool, preferred, directory string) *exec.Cmd {
	specs := toolSpecs(platform, tool)
	if preferred != "" && preferred != "auto" {
		for _, spec := range specs {
			if spec.id == preferred {
				return spec.build(directory)
			}
		}
		return nil
	}
	for _, spec := range specs {
		if cmd := spec.build(directory); cmd != nil {
			return cmd
		}
	}
	return nil
}

func availableToolOptions(platform, tool string) []ToolOption {
	specs := toolSpecs(platform, tool)
	options := make([]ToolOption, 0, len(specs)+1)
	anyAvailable := false
	for _, spec := range specs {
		available := spec.build(".") != nil
		if available {
			anyAvailable = true
		}
		options = append(options, ToolOption{ID: spec.id, Label: spec.label, Available: available})
	}
	return append([]ToolOption{{ID: "auto", Label: "Auto", Available: anyAvailable}}, options...)
}

func isSupportedToolPreference(platform, tool, id string) bool {
	if id == "" || id == "auto" {
		return true
	}
	for _, spec := range toolSpecs(platform, tool) {
		if spec.id == id {
			return true
		}
	}
	return false
}

func toolSpecs(platform, tool string) []toolSpec {
	switch tool {
	case "terminal":
		return terminalSpecs(platform)
	case "editor":
		return editorSpecs(platform)
	default:
		return nil
	}
}

func terminalSpecs(platform string) []toolSpec {
	switch platform {
	case "windows":
		return []toolSpec{
			{
				id: "wt", label: "Windows Terminal",
				build: func(directory string) *exec.Cmd {
					program := findExecutable("wt.exe", filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", "wt.exe"))
					if program == "" {
						return nil
					}
					return exec.Command(program, "-d", directory)
				},
			},
			{
				id: "pwsh", label: "PowerShell 7",
				build: func(directory string) *exec.Cmd {
					program := findExecutable("pwsh.exe", filepath.Join(os.Getenv("ProgramFiles"), "PowerShell", "7", "pwsh.exe"))
					if program == "" {
						return nil
					}
					cmd := exec.Command(program, "-NoExit")
					cmd.Dir = directory
					configureRepositoryTerminal(cmd)
					return cmd
				},
			},
			{
				id: "powershell", label: "Windows PowerShell",
				build: func(directory string) *exec.Cmd {
					systemRoot := os.Getenv("SystemRoot")
					if !filepath.IsAbs(systemRoot) {
						return nil
					}
					program := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
					if !isRegularFile(program) {
						return nil
					}
					cmd := exec.Command(program, "-NoExit")
					cmd.Dir = directory
					configureRepositoryTerminal(cmd)
					return cmd
				},
			},
			{
				id: "git-bash", label: "Git Bash",
				build: func(directory string) *exec.Cmd {
					program := findExecutable("git-bash.exe",
						filepath.Join(os.Getenv("ProgramFiles"), "Git", "git-bash.exe"),
						filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "git-bash.exe"),
					)
					if program == "" {
						return nil
					}
					return exec.Command(program, "--cd="+directory)
				},
			},
			{
				id: "cmd", label: "Command Prompt",
				build: func(directory string) *exec.Cmd {
					systemRoot := os.Getenv("SystemRoot")
					if !filepath.IsAbs(systemRoot) {
						return nil
					}
					cmd := exec.Command(filepath.Join(systemRoot, "System32", "cmd.exe"), "/D", "/K")
					cmd.Dir = directory
					configureRepositoryTerminal(cmd)
					return cmd
				},
			},
		}
	case "darwin":
		return []toolSpec{
			{id: "iterm2", label: "iTerm2", build: macAppCommand("iTerm.app", "iTerm")},
			{id: "warp", label: "Warp", build: macAppCommand("Warp.app", "Warp")},
			{id: "ghostty", label: "Ghostty", build: macAppCommand("Ghostty.app", "Ghostty")},
			{
				id: "terminal", label: "Terminal",
				build: func(directory string) *exec.Cmd {
					return exec.Command("/usr/bin/open", "-a", "Terminal", directory)
				},
			},
		}
	case "linux":
		return []toolSpec{
			{
				id: "env", label: "$TERMINAL",
				build: func(directory string) *exec.Cmd {
					envTerminal := strings.TrimSpace(os.Getenv("TERMINAL"))
					if envTerminal == "" || strings.ContainsAny(envTerminal, " \t\r\n") {
						return nil
					}
					program, err := exec.LookPath(envTerminal)
					if err != nil {
						return nil
					}
					cmd := exec.Command(program)
					cmd.Dir = directory
					return cmd
				},
			},
			{id: "x-terminal-emulator", label: "System Terminal", build: linuxTerminalCommand("x-terminal-emulator", "")},
			{id: "gnome-terminal", label: "GNOME Terminal", build: linuxTerminalCommand("gnome-terminal", "--working-directory")},
			{id: "konsole", label: "Konsole", build: linuxTerminalCommand("konsole", "--workdir")},
			{id: "xfce4-terminal", label: "XFCE Terminal", build: linuxTerminalCommand("xfce4-terminal", "--working-directory")},
			{id: "alacritty", label: "Alacritty", build: linuxTerminalCommand("alacritty", "--working-directory")},
			{id: "kitty", label: "Kitty", build: linuxTerminalCommand("kitty", "--directory")},
			{id: "wezterm", label: "WezTerm", build: func(directory string) *exec.Cmd {
				program, err := exec.LookPath("wezterm")
				if err != nil {
					return nil
				}
				return exec.Command(program, "start", "--cwd", directory)
			}},
			{id: "ghostty", label: "Ghostty", build: func(directory string) *exec.Cmd {
				program, err := exec.LookPath("ghostty")
				if err != nil {
					return nil
				}
				return exec.Command(program, "--working-directory="+directory)
			}},
		}
	default:
		return nil
	}
}

func editorSpecs(platform string) []toolSpec {
	switch platform {
	case "windows":
		localPrograms := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")
		programFiles := os.Getenv("ProgramFiles")
		return []toolSpec{
			{
				id: "vscode", label: "Visual Studio Code",
				build: windowsEditorCommand("Code.exe", []string{"--reuse-window", "--"},
					filepath.Join(localPrograms, "Microsoft VS Code", "Code.exe"),
					filepath.Join(programFiles, "Microsoft VS Code", "Code.exe"),
				),
			},
			{
				id: "cursor", label: "Cursor",
				build: windowsEditorCommand("Cursor.exe", []string{"--reuse-window", "--"},
					filepath.Join(localPrograms, "cursor", "Cursor.exe"),
					filepath.Join(localPrograms, "Cursor", "Cursor.exe"),
				),
			},
			{
				id: "antigravity", label: "Antigravity",
				build: windowsEditorCommand("Antigravity.exe", []string{"--reuse-window", "--"},
					filepath.Join(localPrograms, "Antigravity", "Antigravity.exe"),
					filepath.Join(programFiles, "Antigravity", "Antigravity.exe"),
				),
			},
			{
				id: "windsurf", label: "Windsurf",
				build: windowsEditorCommand("Windsurf.exe", []string{"--reuse-window", "--"},
					filepath.Join(localPrograms, "Windsurf", "Windsurf.exe"),
				),
			},
			{
				id: "vscode-insiders", label: "VS Code Insiders",
				build: windowsEditorCommand("Code - Insiders.exe", []string{"--reuse-window", "--"},
					filepath.Join(localPrograms, "Microsoft VS Code Insiders", "Code - Insiders.exe"),
				),
			},
			{
				id: "zed", label: "Zed",
				build: windowsEditorCommand("Zed.exe", nil,
					filepath.Join(localPrograms, "Zed", "Zed.exe"),
				),
			},
			{
				id: "sublime", label: "Sublime Text",
				build: windowsEditorCommand("subl.exe", nil,
					filepath.Join(programFiles, "Sublime Text", "subl.exe"),
				),
			},
			{id: "webstorm", label: "WebStorm", build: windowsEditorCommand("webstorm64.exe", nil)},
			{id: "idea", label: "IntelliJ IDEA", build: windowsEditorCommand("idea64.exe", nil)},
			{id: "goland", label: "GoLand", build: windowsEditorCommand("goland64.exe", nil)},
		}
	case "darwin":
		return []toolSpec{
			{id: "vscode", label: "Visual Studio Code", build: macAppCommand("Visual Studio Code.app", "Visual Studio Code")},
			{id: "cursor", label: "Cursor", build: macAppCommand("Cursor.app", "Cursor")},
			{id: "antigravity", label: "Antigravity", build: macAppCommand("Antigravity.app", "Antigravity")},
			{id: "windsurf", label: "Windsurf", build: macAppCommand("Windsurf.app", "Windsurf")},
			{id: "vscode-insiders", label: "VS Code Insiders", build: macAppCommand("Visual Studio Code - Insiders.app", "Visual Studio Code - Insiders")},
			{id: "zed", label: "Zed", build: macAppCommand("Zed.app", "Zed")},
			{id: "sublime", label: "Sublime Text", build: macAppCommand("Sublime Text.app", "Sublime Text")},
			{id: "webstorm", label: "WebStorm", build: macAppCommand("WebStorm.app", "WebStorm")},
			{id: "idea", label: "IntelliJ IDEA", build: macAppCommand("IntelliJ IDEA.app", "IntelliJ IDEA")},
			{id: "goland", label: "GoLand", build: macAppCommand("GoLand.app", "GoLand")},
		}
	case "linux":
		return []toolSpec{
			{id: "vscode", label: "Visual Studio Code", build: linuxEditorCommand("code", "--reuse-window", "--")},
			{id: "cursor", label: "Cursor", build: linuxEditorCommand("cursor", "--reuse-window", "--")},
			{id: "antigravity", label: "Antigravity", build: linuxEditorCommand("antigravity", "--reuse-window", "--")},
			{id: "windsurf", label: "Windsurf", build: linuxEditorCommand("windsurf", "--reuse-window", "--")},
			{id: "vscode-insiders", label: "VS Code Insiders", build: linuxEditorCommand("code-insiders", "--reuse-window", "--")},
			{id: "zed", label: "Zed", build: linuxEditorCommand("zed")},
			{id: "sublime", label: "Sublime Text", build: linuxEditorCommand("subl")},
			{id: "webstorm", label: "WebStorm", build: linuxEditorCommand("webstorm")},
			{id: "idea", label: "IntelliJ IDEA", build: linuxEditorCommand("idea")},
			{id: "goland", label: "GoLand", build: linuxEditorCommand("goland")},
		}
	default:
		return nil
	}
}

func findExecutable(pathName string, fallbacks ...string) string {
	if program, err := exec.LookPath(pathName); err == nil {
		return program
	}
	for _, candidate := range fallbacks {
		if filepath.IsAbs(candidate) && isRegularFile(candidate) {
			return candidate
		}
	}
	return ""
}

func isRegularFile(candidate string) bool {
	info, err := os.Stat(candidate)
	return err == nil && info.Mode().IsRegular()
}

func windowsEditorCommand(exe string, prefixArgs []string, fallbacks ...string) func(string) *exec.Cmd {
	return func(directory string) *exec.Cmd {
		program := findExecutable(exe, fallbacks...)
		if program == "" {
			return nil
		}
		args := append(append([]string{}, prefixArgs...), directory)
		return exec.Command(program, args...)
	}
}

func macAppCommand(bundleName, appName string) func(string) *exec.Cmd {
	return func(directory string) *exec.Cmd {
		home, _ := os.UserHomeDir()
		found := false
		for _, candidate := range []string{
			filepath.Join("/Applications", bundleName),
			filepath.Join(home, "Applications", bundleName),
		} {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
		return exec.Command("/usr/bin/open", "-a", appName, directory)
	}
}

func linuxTerminalCommand(binary, dirFlag string) func(string) *exec.Cmd {
	return func(directory string) *exec.Cmd {
		program, err := exec.LookPath(binary)
		if err != nil {
			return nil
		}
		if dirFlag == "" {
			cmd := exec.Command(program)
			cmd.Dir = directory
			return cmd
		}
		return exec.Command(program, dirFlag, directory)
	}
}

func linuxEditorCommand(binary string, prefixArgs ...string) func(string) *exec.Cmd {
	return func(directory string) *exec.Cmd {
		program, err := exec.LookPath(binary)
		if err != nil {
			return nil
		}
		args := append(append([]string{}, prefixArgs...), directory)
		return exec.Command(program, args...)
	}
}

// A short-lived launcher can delegate to an existing process. Report the
// observation without claiming that the receiving process inherited PATH.
func startPreparedTool(ctx context.Context, cmd *exec.Cmd, env []string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if cmd == nil {
		return false, errors.New("desktop application unavailable")
	}
	for i, arg := range cmd.Args {
		if arg == "--reuse-window" {
			cmd.Args[i] = "--new-window"
		}
	}
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return false, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return true, err
	case <-time.After(500 * time.Millisecond):
		return false, nil
	}
}
