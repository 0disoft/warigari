package application

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

// Activation describes only the path delta. Never return the inherited environment.
type Activation struct {
	Directory string                    `json:"directory"`
	Paths     []string                  `json:"pathEntries"`
	Report    storage.EnvironmentReport `json:"report"`
	CanLaunch bool                      `json:"canLaunch"`
}

func (s *Service) Activation(ctx context.Context, ws, id string) (Activation, error) {
	a := Activation{Paths: []string{}}
	store, err := s.stateStore()
	if err != nil {
		return a, err
	}
	a.Directory, err = store.RepositoryDirectory(ctx, ws, id)
	if err != nil {
		return a, err
	}
	a.Report, err = store.Environment(ctx, ws, storage.EnvironmentOptions{IDs: []string{id}}, s.environmentTools())
	if err != nil {
		return a, err
	}
	current, err := store.RepositoryDirectory(ctx, ws, id)
	if err != nil || current != a.Directory {
		return a, domain.Fail("PLAN_STALE", "The project moved during environment verification.")
	}
	if a.Report.Ready != 1 {
		return a, nil
	}
	for _, action := range a.Report.Actions {
		if action.State == "managed" {
			dir := filepath.Dir(action.Executable)
			if strings.ContainsRune(dir, os.PathListSeparator) {
				return a, domain.Fail("PATH_INVALID", "The runtime directory cannot be represented in PATH.")
			}
			if !slices.Contains(a.Paths, dir) {
				a.Paths = append(a.Paths, dir)
			}
		}
	}
	// Check the effective launch order, including other binaries bundled with runtimes.
	for i, action := range a.Report.Actions {
		if !slices.Contains([]string{"node", "go", "python", "bun"}, action.Tool) {
			continue
		}
		name := action.Tool
		if name == "python" && strings.HasPrefix(filepath.Base(action.Executable), "python3") {
			name = "python3"
		}
		path, err := a.Resolve(name)
		if err != nil && action.Tool == "python" {
			path, err = a.Resolve("python3")
		}
		if err != nil {
			return a, nil
		}
		if action.State == "managed" {
			expected, e1 := os.Stat(action.Executable)
			actual, e2 := os.Stat(path)
			if e1 != nil || e2 != nil || !os.SameFile(expected, actual) {
				return a, nil
			}
		} else {
			verified, ok := directToolExecutable(path, a.Directory)
			if !ok {
				return a, nil
			}
			status := s.probeExecutable(ctx, verified, action.Tool)
			if status.State != "installed" || action.Version != "" && status.Installed != action.Version {
				return a, nil
			}
			for _, src := range a.Report.Readiness.Projects[0].Environment.Sources {
				for _, tool := range src.Tools {
					if tool.VersionCheck != nil && tool.VersionCheck.Installed != "" && tool.VersionCheck.Installed != status.Installed && (tool.Name == action.Tool || action.Tool == "node" && tool.Name == "nodejs" || action.Tool == "go" && tool.Name == "golang") {
						return a, nil
					}
				}
			}
			a.Report.Actions[i].Version = status.Installed
			a.Report.Actions[i].Executable = verified
		}
	}
	a.CanLaunch = true
	return a, nil
}

func (a Activation) Resolve(name string) (string, error) {
	if filepath.Base(name) != name || filepath.VolumeName(name) != "" {
		if !filepath.IsAbs(name) {
			name = filepath.Join(a.Directory, name)
		}
		return exec.LookPath(name)
	}
	for _, dir := range a.Paths {
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path, nil
		}
	}
	return exec.LookPath(name)
}

func (a Activation) ChildEnvironment(env []string) []string {
	out := slices.Clone(env)
	if len(a.Paths) == 0 {
		return out
	}
	prefix := strings.Join(a.Paths, string(os.PathListSeparator))
	for i, entry := range out {
		key, value, ok := strings.Cut(entry, "=")
		if ok && (key == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(key, "PATH")) {
			if value != "" {
				value = string(os.PathListSeparator) + value
			}
			out[i] = key + "=" + prefix + value
			return out
		}
	}
	return append(out, "PATH="+prefix)
}
