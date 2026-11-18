package application

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"warigari"
	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

func (s *Service) UpdateStatus(ctx context.Context, id string) Result {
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
