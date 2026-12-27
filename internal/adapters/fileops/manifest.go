package fileops

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

// Store hashes rather than private filenames in the recovery journal.
type Manifest map[string]string

func fingerprint(root *os.Root, name string, mount uint64) (string, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", domain.Fail("PLAN_STALE", "Linked and special files cannot be purged from quarantine.")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(actual, info) {
		return "", domain.Fail("PLAN_STALE", "An entry changed during quarantine inspection.")
	}
	m, err := purgeMount(f)
	if err != nil || m != mount {
		return "", domain.Fail("PRECONDITION_FAILED", "Cannot verify the quarantine filesystem boundary.")
	}
	id, err := discovery.FileIdentity(f)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s:%d:", id, actual.Mode())
	if !actual.IsDir() {
		if _, err = io.Copy(h, f); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func ReviewTree(ctx context.Context, workspace *os.Root, source string) (Manifest, error) {
	if err := discovery.NoLinks(workspace, source, true); err != nil {
		return nil, err
	}
	base, err := workspace.Open(".")
	if err != nil {
		return nil, err
	}
	defer base.Close()
	mount, err := purgeMount(base)
	if err != nil {
		return nil, err
	}
	tree, err := workspace.OpenRoot(source)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	entries := Manifest{}
	err = fs.WalkDir(tree.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(entries) >= 20000 {
			return domain.Fail("PRECONDITION_FAILED", "The quarantine review exceeds 20,000 entries.")
		}
		value, err := fingerprint(tree, p, mount)
		if err == nil {
			entries[domain.Digest([]byte(p))] = value
		}
		return err
	})
	return entries, err
}

func (m Manifest) verify(root *os.Root, name, relative string, mount uint64) error {
	if m == nil {
		return nil
	}
	value, err := fingerprint(root, name, mount)
	if err != nil {
		return err
	}
	if m[domain.Digest([]byte(path.Clean(relative)))] != value {
		return domain.Fail("PLAN_STALE", "The quarantined tree changed after approval.")
	}
	return nil
}
