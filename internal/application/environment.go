package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func (s *Service) environment(ctx context.Context, request Request, store *storage.Store) Result {
	var opts storage.EnvironmentOptions
	raw, _ := json.Marshal(request.Arguments)
	if json.Unmarshal(raw, &opts) != nil {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Invalid environment selection.")
	}
	if request.Command == "environment.inventory" {
		inventory, err := store.RuntimeInventory(ctx, s.environmentTools())
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, inventory)
	}
	if request.Command == "environment.show" {
		id, _ := request.Arguments["repositoryId"].(string)
		activation, err := s.Activation(ctx, request.WorkspaceID, id)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, activation)
	}
	if request.Command == "environment.save" {
		id, _ := request.Arguments["repositoryId"].(string)
		spec, err := store.SaveEnvironment(ctx, request.WorkspaceID, id, opts.Versions, opts.Names)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, spec)
	}
	tools := s.environmentTools()
	var report storage.EnvironmentReport
	var err error
	if request.Command == "environment.apply" {
		report, err = store.ApplyEnvironment(ctx, request.WorkspaceID, opts, tools)
	} else {
		report, err = store.Environment(ctx, request.WorkspaceID, opts, tools)
	}
	if err != nil {
		result := failResult(request.RequestID, err)
		if result.Errors[0].Code == "PARTIAL_FAILURE" {
			result.Data = report
		}
		return result
	}
	return Success(request.RequestID, report)
}

func (s *Service) miseExecutable(root string) string {
	tool, err := s.Lookup("mise")
	if err != nil {
		return ""
	}
	path, ok := directToolExecutable(tool, root)
	if !ok {
		return ""
	}
	return path
}

func (s *Service) managedExecutable(ctx context.Context, root, destination, tool, version string) string {
	base := filepath.Join(destination, "installs", tool, version)
	executable := tool
	if s.OS == "windows" {
		executable += ".exe"
	}
	for _, relative := range []string{filepath.Join("bin", executable), executable, filepath.Join("bin", "python3")} {
		if relative == filepath.Join("bin", "python3") && tool != "python" {
			continue
		}
		path, ok := directToolExecutable(filepath.Join(base, relative), root)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(base, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		timeout := 2 * time.Second
		// A newly installed Windows binary can take several seconds on its first launch.
		if s.OS == "windows" {
			timeout = 10 * time.Second
		}
		observed := s.probeWithTimeout(ctx, path, tool, timeout)
		if observed.State == "installed" && observed.Installed == version {
			return path
		}
	}
	return ""
}

// Run only a reviewed core runtime request outside the checkout. Keep downloads,
// configuration and state separate from the user's default mise installation.
func (s *Service) installRuntime(ctx context.Context, manager, destination, tool, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, manager, "install", tool+"@"+version)
	cmd.Dir = destination
	cmd.Env = []string{"MISE_DATA_DIR=" + destination, "MISE_CONFIG_DIR=" + filepath.Join(destination, "config"), "MISE_STATE_DIR=" + filepath.Join(destination, "state"), "MISE_CACHE_DIR=" + filepath.Join(destination, "cache"), "MISE_YES=1", "HOME=" + destination, "USERPROFILE=" + destination}
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "LOCALAPPDATA", "APPDATA", "PATH"} {
		if value := s.Env(key); value != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.WaitDelay = time.Second
	if _, err := os.Stat(manager); err != nil {
		return domain.Fail("DEPENDENCY_MISSING", "The reviewed mise installation is unavailable.")
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if state := cmd.ProcessState; state != nil {
			if code := state.ExitCode(); code >= 0 {
				return domain.Fail("IO_FAILED", fmt.Sprintf("mise exited with code %d", code))
			}
			return domain.Fail("IO_FAILED", "mise was terminated")
		}
		return domain.Fail("IO_FAILED", "mise could not start")
	}
	return nil
}

func (s *Service) environmentTools() storage.EnvironmentTools {
	return storage.EnvironmentTools{Available: s.localToolAvailability(), Lookup: s.Lookup, Probe: s.projectToolVersion, Manager: s.miseExecutable, Managed: s.managedExecutable, Install: s.installRuntime}
}

func (s *Service) workspaceHealth(ctx context.Context, r Request, store *storage.Store) Result {
	var args struct {
		Locations bool     `json:"locations"`
		Inspect   bool     `json:"inspect"`
		IDs       []string `json:"repositoryIds"`
		Names     []string `json:"credentialNames"`
	}
	raw, _ := json.Marshal(r.Arguments)
	if json.Unmarshal(raw, &args) != nil {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Invalid workspace health selection.")
	}
	var tools storage.EnvironmentTools
	if args.Locations {
		if args.Inspect || len(args.Names) > 0 {
			return Failure(r.RequestID, "INVALID_ARGUMENT", "Compare locations separately from environment inspection.")
		}
		report, err := store.WorkspaceLocations(ctx, r.WorkspaceID, args.IDs)
		if err != nil {
			return failResult(r.RequestID, err)
		}
		return Success(r.RequestID, report)
	}
	if args.Inspect {
		tools = s.environmentTools()
	}
	report, err := store.WorkspaceHealthReport(ctx, r.WorkspaceID, args.IDs, args.Names, args.Inspect, tools)
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, report)
}
