package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"warigari/internal/domain"
)

const (
	workbenchSampleInterval = 2 * time.Second
	workbenchDirectoryAudit = 15 * time.Second
)

type WorkbenchRevisions struct {
	State     string `json:"state"`
	Files     string `json:"files"`
	Git       string `json:"git"`
	Sync      string `json:"sync"`
	Profile   string `json:"profile"`
	Selection string `json:"selection"`
	Remotes   string `json:"remotes"`
}

type observedDirectory struct {
	stamp, revision string
	checked         time.Time
}

type workbenchObserver struct {
	mu          sync.Mutex
	last        time.Time
	revisions   WorkbenchRevisions
	directories [5]observedDirectory
}

// ObserveWorkbench samples private metadata without opening workspace folders,
// reading document contents, or entering the recovery path.
func (s *Store) ObserveWorkbench(ctx context.Context) (WorkbenchRevisions, error) {
	observer := &s.workbench
	observer.mu.Lock()
	defer observer.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return WorkbenchRevisions{}, err
	}
	now := time.Now()
	if now.Sub(observer.last) < workbenchSampleInterval {
		return observer.revisions, nil
	}
	revisions, err := observer.observe(ctx, s.Directory, now)
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	observer.last, observer.revisions = now, revisions
	return revisions, nil
}

func (o *workbenchObserver) observe(ctx context.Context, dataDirectory string, now time.Time) (WorkbenchRevisions, error) {
	root, err := os.OpenRoot(dataDirectory)
	if errors.Is(err, fs.ErrNotExist) {
		o.directories = [5]observedDirectory{}
		return WorkbenchRevisions{}, nil
	}
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	defer root.Close()
	var revisions WorkbenchRevisions
	for _, file := range []struct {
		path string
		out  *string
	}{
		{"state.json", &revisions.State},
		{"github-profile.json", &revisions.Profile},
	} {
		info, err := root.Lstat(file.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return WorkbenchRevisions{}, err
		}
		*file.out = domain.Digest([]byte(workbenchStamp(info)))
	}
	for i, directory := range []struct {
		path    string
		out     *string
		matches func(string) bool
	}{
		{"operations", &revisions.Files, operationFile.MatchString},
		{"git-operations", &revisions.Git, operationFile.MatchString},
		{"sync-operations", &revisions.Sync, operationFile.MatchString},
		{"git-remotes", &revisions.Remotes, func(name string) bool {
			id, ok := strings.CutSuffix(name, ".json")
			return ok && restoreRepositoryID.MatchString(id)
		}},
		{".", &revisions.Selection, func(name string) bool {
			return (strings.HasPrefix(name, "restore-projects-") || strings.HasPrefix(name, "restore-progress-")) && strings.HasSuffix(name, ".json")
		}},
	} {
		value, err := o.directories[i].revisionAt(ctx, root, now, directory.path, directory.matches)
		if err != nil {
			return WorkbenchRevisions{}, err
		}
		*directory.out = value
	}
	return revisions, nil
}

func workbenchStamp(info fs.FileInfo) string {
	return fmt.Sprintf("%d:%d:%d", info.ModTime().UnixNano(), info.Size(), info.Mode())
}

func (d *observedDirectory) revisionAt(ctx context.Context, root *os.Root, now time.Time, path string,
	matches func(string) bool) (string, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		*d = observedDirectory{}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", domain.Fail("IO_FAILED", "The observation directory is unavailable.")
	}
	stamp := workbenchStamp(info)
	if stamp == d.stamp && now.Sub(d.checked) < workbenchDirectoryAudit {
		return d.revision, nil
	}
	entries, err := fs.ReadDir(root.FS(), path)
	if err != nil {
		return "", err
	}
	var signature strings.Builder
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !matches(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&signature, "%s %s\n", entry.Name(), workbenchStamp(info))
	}
	// Recheck occasionally even when an in-place update leaves the directory stamp unchanged.
	d.stamp, d.revision, d.checked = stamp, domain.Digest([]byte(signature.String())), now
	return d.revision, nil
}
