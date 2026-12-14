package application

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"warigari/internal/adapters/storage"
)

var installedToolVersion = map[string]*regexp.Regexp{
	"rustc":  regexp.MustCompile("(?m)^rustc ([0-9]+[.][0-9]+[.][0-9]+)(?: |$)"),
	"java":   regexp.MustCompile("(?m)^(?:openjdk|java) ([0-9]+(?:[.][0-9]+){0,2})(?: |$)"),
	"node":   regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)$`),
	"go":     regexp.MustCompile(`^go version go([0-9]+\.[0-9]+(?:\.[0-9]+)?) [a-z0-9]+/[a-z0-9]+$`),
	"python": regexp.MustCompile(`^Python ([0-9]+\.[0-9]+\.[0-9]+)$`),
	"bun":    regexp.MustCompile("^([0-9]+\\.[0-9]+\\.[0-9]+)$"),
	"npm":    regexp.MustCompile("^([0-9]+\\.[0-9]+\\.[0-9]+)$"),
	"pnpm":   regexp.MustCompile("^([0-9]+\\.[0-9]+\\.[0-9]+)$"),
	"yarn":   regexp.MustCompile("^([0-9]+\\.[0-9]+\\.[0-9]+)$"),
}

func (s *Service) projectToolVersion(ctx context.Context, root, tool string) storage.ToolVersionReadiness {
	review := storage.ToolVersionReadiness{State: "review"}
	pattern := installedToolVersion[tool]
	if pattern == nil {
		return review
	}
	executable, err := s.Lookup(tool)
	if tool == "python" && errors.Is(err, exec.ErrNotFound) {
		executable, err = s.Lookup("python3")
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return storage.ToolVersionReadiness{State: "missing"}
	}
	if err != nil {
		return review
	}
	path, ok := directToolExecutable(executable, root)
	if !ok {
		return review
	}
	return s.probeExecutable(ctx, path, tool)
}

func (s *Service) probeExecutable(ctx context.Context, path, tool string) storage.ToolVersionReadiness {
	return s.probeWithTimeout(ctx, path, tool, 2*time.Second)
}

func (s *Service) probeWithTimeout(ctx context.Context, path, tool string, timeout time.Duration) storage.ToolVersionReadiness {
	review := storage.ToolVersionReadiness{State: "review"}
	pattern := installedToolVersion[tool]
	if pattern == nil {
		return review
	}
	args := []string{"--version"}
	switch tool {
	case "go":
		args = []string{"version"}
	case "python":
		args = []string{"-I", "-S", "--version"}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = []string{"GOENV=off", "GOTOOLCHAIN=local"}
	for _, key := range []string{"SystemRoot", "WINDIR"} {
		if value := s.Env(key); value != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.WaitDelay = 200 * time.Millisecond
	var output versionOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	if cmd.Run() != nil {
		return review
	}
	match := pattern.FindStringSubmatch(strings.TrimSpace(output.buffer.String()))
	if len(match) != 2 || len(match[1]) > 26 {
		return review
	}
	return storage.ToolVersionReadiness{State: "installed", Installed: match[1]}
}

type versionOutput struct{ buffer bytes.Buffer }

func (b *versionOutput) Write(data []byte) (int, error) {
	if len(data) > 1024-b.buffer.Len() {
		return 0, io.ErrShortWrite
	}
	return b.buffer.Write(data)
}

func directToolExecutable(executable, root string) (string, bool) {
	if !filepath.IsAbs(executable) || toolManagerShim(executable) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil || toolManagerShim(resolved) {
		return "", false
	}
	workspace, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	if relative, err := filepath.Rel(workspace, resolved); err == nil && filepath.IsLocal(relative) {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	file, err := os.Open(resolved)
	if err != nil {
		return "", false
	}
	defer file.Close()
	var header [4]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return "", false
	}
	switch header {
	case [4]byte{127, 'E', 'L', 'F'}, [4]byte{0xcf, 0xfa, 0xed, 0xfe}, [4]byte{0xfe, 0xed, 0xfa, 0xcf},
		[4]byte{0xca, 0xfe, 0xba, 0xbe}, [4]byte{0xca, 0xfe, 0xba, 0xbf}:
		return resolved, true
	default:
		return resolved, header[0] == 'M' && header[1] == 'Z'
	}
}

func toolManagerShim(path string) bool {
	path = "/" + strings.ToLower(filepath.ToSlash(path))
	return strings.Contains(path, "/shims/") || strings.Contains(path, "/windowsapps/") ||
		strings.Contains(path, "/volta/bin/")
}
