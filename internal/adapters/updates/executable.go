package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"warigari/internal/domain"
)

type Executable struct {
	Version      string `json:"version"`
	API          int    `json:"apiVersion"`
	Schema       int    `json:"schemaVersion"`
	OS           string `json:"platform"`
	Arch         string `json:"architecture"`
	ReleaseBuild bool   `json:"archiveUpdates"`
}

func InspectExecutable(ctx context.Context, path string) (Executable, error) {
	var result struct {
		OK   bool       `json:"ok"`
		Data Executable `json:"data"`
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, path, "__verify-release", "--json").Output()
	if err != nil {
		switch ctx.Err() {
		case context.Canceled:
			return Executable{}, domain.Fail("CANCELLED", "Release executable verification was cancelled.")
		case context.DeadlineExceeded:
			return Executable{}, domain.Fail("IO_FAILED", "Release executable verification timed out.")
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return Executable{}, domain.Fail("IO_FAILED", "The release verification process could not be run.")
		}
	}
	if err != nil || json.Unmarshal(raw, &result) != nil || !result.OK {
		return Executable{}, domain.Fail("SCHEMA_INVALID", "The release executable or its bundled UI could not be verified.")
	}
	return result.Data, nil
}

func (e Executable) Compatible(expected Executable) bool {
	return e == expected && e.ReleaseBuild
}

func (e Executable) NewerThan(version string) bool {
	a, b := parseVersion(e.Version), parseVersion(version)
	return a != nil && b != nil && compare(a, b) > 0
}

func CurrentExecutable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

// PublishExecutable rechecks the destination identity immediately before replacing it.
func PublishExecutable(target, staged string, existing os.FileInfo, version string) error {
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, existing) {
		return domain.Fail("PLAN_STALE", "The installed executable changed before replacement.")
	}
	if err := os.Chmod(staged, existing.Mode().Perm()); err != nil {
		return domain.Fail("IO_FAILED", "The executable permissions could not be preserved.")
	}
	if err := replaceExecutable(target, staged, version); err != nil {
		return fmt.Errorf("could not replace the installed executable: %w", err)
	}
	return nil
}
