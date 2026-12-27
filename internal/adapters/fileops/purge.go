package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

// Purge only accepts a directory that was already moved under an operation's
// reserved parent. Every descent stays rooted and checks the mount boundary.
func Purge(ctx context.Context, workspace *os.Root, staged, parentID, checkoutID string) error {
	return PurgeReviewed(ctx, workspace, staged, parentID, checkoutID, nil)
}
func PurgeReviewed(ctx context.Context, workspace *os.Root, staged, parentID, checkoutID string, review Manifest) error {
	if err := Relative(staged, true); err != nil {
		return err
	}
	parent, err := workspace.OpenRoot(path.Dir(staged))
	if err != nil {
		return err
	}
	defer parent.Close()
	f, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	if id, err := discovery.FileIdentity(f); err != nil || id != parentID {
		return domain.Fail("PLAN_STALE", "The deletion staging directory changed.")
	}
	mount, err := purgeMount(f)
	if err != nil {
		return domain.Fail("PRECONDITION_FAILED", "The staging filesystem boundary could not be verified.")
	}
	return purgeDirectory(ctx, parent, path.Base(staged), checkoutID, mount, review, ".")
}

func purgeDirectory(ctx context.Context, parent *os.Root, name, expectedID string, mount uint64, review Manifest, relative string) error {
	if err := review.verify(parent, name, relative, mount); err != nil {
		return err
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return domain.Fail("PLAN_STALE", "A directory in the staged checkout was replaced.")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	actual, statErr := f.Stat()
	childMount, mountErr := purgeMount(f)
	var identityErr error
	if expectedID != "" {
		var identity string
		identity, identityErr = discovery.FileIdentity(f)
		if identityErr == nil && identity != expectedID {
			identityErr = domain.Fail("PLAN_STALE", "The staged checkout identity changed.")
		}
	}
	f.Close()
	if identityErr != nil {
		return identityErr
	}
	if statErr != nil || !os.SameFile(info, actual) {
		return domain.Fail("PLAN_STALE", "A directory changed during checkout deletion.")
	}
	if mountErr != nil || childMount != mount {
		return domain.Fail("PRECONDITION_FAILED", "Checkout deletion stopped at a mounted or unverifiable filesystem.")
	}

	for {
		if ctx.Err() != nil {
			return domain.Fail("CANCELLED", "Checkout deletion stopped. Resume to delete the remaining files.")
		}
		// Reopen the directory each time. Removing entries while reading an
		// open directory can make its enumeration skip other entries.
		reader, err := dir.Open(".")
		if err != nil {
			return err
		}
		entries, err := reader.ReadDir(256)
		reader.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(entries) == 0 {
			break
		}
		for _, entry := range entries {
			child := path.Join(relative, entry.Name())
			if entry.IsDir() {
				err = purgeDirectory(ctx, dir, entry.Name(), "", mount, review, child)
			} else {
				if err = review.verify(dir, entry.Name(), child, mount); err != nil {
					return err
				}
				err = dir.Remove(entry.Name())
			}
			if err != nil {
				return err
			}
		}
	}
	if err := dir.Close(); err != nil {
		return err
	}
	current, err := parent.Lstat(name)
	if err != nil || !os.SameFile(info, current) {
		return domain.Fail("PLAN_STALE", "A directory was replaced during checkout deletion.")
	}
	return parent.Remove(name)
}
