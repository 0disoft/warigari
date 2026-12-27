package application

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"warigari"
	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

func (s *Service) SupportsArchiveUpdates() bool {
	return warigari.ReleaseBinary() && !filepath.IsAbs(s.Env("WARIGARI_PACKAGE_LAUNCH"))
}

func (s *Service) UpdateStatus(ctx context.Context, id string) Result {
	if s.SupportsArchiveUpdates() {
		status, _, err := updates.CheckArchive(ctx, warigari.Version(), s.OS, s.Arch)
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, status)
	}
	status, err := updates.Check(ctx, warigari.Version(), s.OS, s.Arch, s.Env("WARIGARI_UPDATE_REGISTRY"))
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, status)
}

func (s *Service) WithLifecycle(exclusive bool, action func() error) error {
	store, err := s.stateStore()
	if err != nil {
		return err
	}
	cache, err := s.CacheDir()
	if err != nil {
		return domain.Fail("IO_FAILED", "The user cache directory could not be resolved.")
	}
	cache = filepath.Join(cache, "warigari")
	keys := []string{store.Directory}
	if entry := s.Env("WARIGARI_PACKAGE_LAUNCH"); filepath.IsAbs(entry) && !strings.EqualFold(entry, store.Directory) {
		keys = append(keys, entry)
	}
	for _, key := range keys {
		lock, err := storage.Lifecycle(cache, key, exclusive)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	return action()
}

func (s *Service) HoldUpgrade(ctx context.Context, input io.Reader, ready func(*string) error) error {
	return s.WithLifecycle(true, func() error {
		store, err := s.stateStore()
		if err != nil {
			return err
		}
		return store.WithUpgrade(ctx, func(backup *string) error {
			if err := ready(backup); err != nil {
				return err
			}
			_, err := io.Copy(io.Discard, input)
			return err
		})
	})
}

// AutoUpgradeArchive prepares the release before taking the snapshot writer lock.
// The running process keeps its loaded version and the next launch uses the replacement.
func (s *Service) AutoUpgradeArchive(ctx context.Context) (updates.Status, error) {
	if !s.SupportsArchiveUpdates() {
		return updates.Status{State: "unsupported"}, nil
	}
	return s.upgradeArchive(ctx, nil)
}

func (s *Service) UpgradeArchive(ctx context.Context, id string, expected *string) Result {
	if !s.SupportsArchiveUpdates() {
		return Failure(id, "INSTALLATION_AMBIGUOUS", "The current executable does not support archive updates.")
	}
	status, err := s.upgradeArchive(ctx, expected)
	if err != nil {
		return failResult(id, err)
	}
	if expected == nil && status.State == "available" && status.Latest != nil && updates.CrossesMajor(status.Installed, *status.Latest) {
		return Failure(id, "USER_SELECTION_REQUIRED", "Review the release and supply its version with --target to install a new major version.")
	}
	return Success(id, status)
}

func (s *Service) upgradeArchive(ctx context.Context, expected *string) (updates.Status, error) {
	current := updates.Executable{
		Version: warigari.Version(), API: APIVersion, Schema: 1,
		OS: s.OS, Arch: s.Arch, ReleaseBuild: true,
	}
	status, candidate, err := updates.CheckArchive(ctx, current.Version, s.OS, s.Arch)
	if err != nil {
		return status, err
	}
	var install func() (string, *string, error)
	if candidate != nil {
		install = func() (string, *string, error) {
			return s.applyArchiveCandidate(ctx, candidate, current, expected)
		}
	}
	return applyArchiveObservation(status, expected, install)
}

func applyArchiveObservation(status updates.Status, expected *string, install func() (string, *string, error)) (updates.Status, error) {
	if expected != nil && (status.Latest == nil || *status.Latest != *expected) {
		return status, domain.Fail("PLAN_STALE", "The latest release differs from the reviewed target. Check for updates again.")
	}
	if expected == nil && status.Latest != nil && updates.CrossesMajor(status.Installed, *status.Latest) {
		return status, nil
	}
	if install == nil {
		return status, nil
	}
	installed, backup, err := install()
	if err != nil {
		return status, err
	}
	status.Previous = status.Installed
	status.Installed = installed
	status.BackupID = backup
	status.State = "upgraded"
	status.RestartRequired = true
	return status, nil
}

func archiveTargetIdentity(target string) (os.FileInfo, error) {
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, domain.Fail("PLAN_STALE", "The installation path no longer refers to a regular executable.")
	}
	// Windows path-based Stat may defer loading the file ID until SameFile.
	// Capture it now from the handle, before staging a replacement.
	file, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	identity, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !identity.Mode().IsRegular() || !os.SameFile(info, identity) {
		return nil, domain.Fail("PLAN_STALE", "The installation path changed during inspection.")
	}
	return identity, nil
}

func (s *Service) applyArchiveCandidate(ctx context.Context, candidate *updates.ArchiveUpdate, current updates.Executable, expected *string) (string, *string, error) {
	target, err := updates.CurrentExecutable()
	if err != nil {
		return "", nil, err
	}
	cache, err := s.CacheDir()
	if err != nil {
		return "", nil, err
	}
	lock, err := storage.Lifecycle(filepath.Join(cache, "warigari"), target+".archive-update", true)
	if err != nil {
		return "", nil, err
	}
	defer lock.Close()
	identity, err := archiveTargetIdentity(target)
	if err != nil {
		return "", nil, err
	}
	onDisk, err := updates.InspectExecutable(ctx, target)
	if err != nil {
		return "", nil, err
	}
	if !onDisk.Compatible(current) {
		advanced := current
		advanced.Version = onDisk.Version
		if onDisk.Compatible(advanced) && onDisk.NewerThan(current.Version) && (expected == nil || onDisk.Version == *expected) {
			return onDisk.Version, nil, nil
		}
		return "", nil, domain.Fail("PLAN_STALE", "The installed executable no longer matches the reviewed archive upgrade.")
	}
	backup, err := s.installArchiveUpdate(ctx, candidate, current, target, identity)
	return candidate.Version(), backup, err
}

func (s *Service) installArchiveUpdate(ctx context.Context, candidate *updates.ArchiveUpdate, current updates.Executable, target string, identity os.FileInfo) (*string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	staged, err := candidate.Stage(ctx, target, s.OS)
	if err != nil {
		return nil, err
	}
	defer os.Remove(staged)
	actual, err := updates.InspectExecutable(ctx, staged)
	if err != nil {
		return nil, err
	}
	expected := current
	expected.Version = candidate.Version()
	if !actual.Compatible(expected) {
		return nil, domain.Fail("SCHEMA_UNSUPPORTED", "The release version, platform, archive support, or data contract could not be verified.")
	}
	store, err := s.stateStore()
	if err != nil {
		return nil, err
	}
	var backupID *string
	if err := store.WithUpgrade(ctx, func(backup *string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		backupID = backup
		return updates.PublishExecutable(target, staged, identity, current.Version)
	}); err != nil {
		return nil, err
	}
	return backupID, nil
}
