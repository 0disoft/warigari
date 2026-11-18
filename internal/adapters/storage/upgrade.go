package storage

import (
	"context"
	"errors"
	"github.com/gofrs/flock"
	"os"
	"path/filepath"
	"strings"
	"warigari/internal/domain"
)

// Lifecycle holds a shared UI lease or an exclusive upgrade lease in user cache.
// The lock is external to the directories replaced by a package manager.
func Lifecycle(cache, key string, exclusive bool) (*flock.Flock, error) {
	if !filepath.IsAbs(cache) || !filepath.IsAbs(key) {
		return nil, domain.Fail("PATH_INVALID", "An absolute Warigari cache and installation path are required.")
	}
	if canonical, err := filepath.EvalSymlinks(key); err == nil {
		key = canonical
	} else {
		parent, err := filepath.EvalSymlinks(filepath.Dir(key))
		if err == nil {
			key = filepath.Join(parent, filepath.Base(key))
		}
	}
	if os.PathSeparator == '\\' {
		key = strings.ToLower(key)
	}
	directory := filepath.Join(cache, "lifecycle")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, domain.Fail("IO_FAILED", "The lifecycle lock directory could not be prepared.")
	}
	name := filepath.Join(directory, strings.TrimPrefix(domain.Digest([]byte(key)), "sha256:")+".lock")
	if info, err := os.Lstat(name); err == nil && (!info.Mode().IsRegular() || info.Size() != 0) || err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, domain.Fail("IO_FAILED", "The lifecycle lock is not a regular empty file.")
	}
	lock := flock.New(name, flock.SetPermissions(0600))
	var ok bool
	var err error
	if exclusive {
		ok, err = lock.TryLock()
	} else {
		ok, err = lock.TryRLock()
	}
	if err != nil || !ok {
		_ = lock.Close()
		return nil, domain.Fail("STATE_LOCKED", "Stop the running Warigari UI or wait for the current upgrade to finish.")
	}
	return lock, nil
}

// WithUpgrade holds the metadata exclusion through package installation and verification.
func (s *Store) WithUpgrade(ctx context.Context, ready func(*string) error) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		if err := s.guardOperations(root); err != nil {
			return err
		}
		view, err := s.load(root, false)
		if err != nil {
			return err
		}
		if !view.Initialized {
			return ready(nil)
		}
		raw, err := read(root, "state.json")
		if err != nil || domain.Digest(raw) != *view.Digest {
			return domain.Fail("PLAN_STALE", "The current snapshot changed before the upgrade backup.")
		}
		if err = s.backup(root, raw); err != nil {
			return domain.Fail("IO_FAILED", "The current snapshot could not be backed up.")
		}
		name := filepath.Base(snapshotName(*view.Digest))
		return ready(&name)
	})
}
