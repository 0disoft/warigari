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
func (s *Service) AutoUpgradeArchive(ctx context.Context) (string, error) {
	if !s.SupportsArchiveUpdates() {
		return "", nil
	}
	current := updates.Executable{
		Version: warigari.Version(), API: APIVersion, Schema: 1,
		OS: s.OS, Arch: s.Arch, ReleaseBuild: true,
	}
	_, candidate, err := updates.CheckArchive(ctx, current.Version, s.OS, s.Arch)
	if err != nil || candidate == nil {
		return "", err
	}
	target, err := updates.CurrentExecutable()
	if err != nil {
		return "", err
	}
	cache, err := s.CacheDir()
	if err != nil {
		return "", err
	}
	lock, err := storage.Lifecycle(filepath.Join(cache, "warigari"), target+".archive-update", true)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	identity, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if !identity.Mode().IsRegular() {
		return "", domain.Fail("PLAN_STALE", "The installation path no longer refers to a regular executable.")
	}
	onDisk, err := updates.InspectExecutable(ctx, target)
	if err != nil {
		return "", err
	}
	if !onDisk.Compatible(current) {
		advanced := current
		advanced.Version = onDisk.Version
		if onDisk.Compatible(advanced) && onDisk.NewerThan(current.Version) {
			return onDisk.Version, nil
		}
		return "", domain.Fail("PLAN_STALE", "The installed executable no longer matches the running archive build.")
	}
	return s.installArchiveUpdate(ctx, candidate, current, target, identity)
}

func (s *Service) installArchiveUpdate(ctx context.Context, candidate *updates.ArchiveUpdate, current updates.Executable, target string, identity os.FileInfo) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	staged, err := candidate.Stage(ctx, target, s.OS)
	if err != nil {
		return "", err
	}
	defer os.Remove(staged)
	actual, err := updates.InspectExecutable(ctx, staged)
	if err != nil {
		return "", err
	}
	expected := current
	expected.Version = candidate.Version()
	if !actual.Compatible(expected) {
		return "", domain.Fail("SCHEMA_UNSUPPORTED", "The release version, platform, archive support, or data contract could not be verified.")
	}
	store, err := s.stateStore()
	if err != nil {
		return "", err
	}
	if err := store.WithUpgrade(ctx, func(*string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return updates.PublishExecutable(target, staged, identity, current.Version)
	}); err != nil {
		return "", err
	}
	return candidate.Version(), nil
}
