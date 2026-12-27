package storage

import (
	"context"
	"encoding/json"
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
	State      string `json:"state"`
	Catalog    string `json:"catalog"`
	Placements string `json:"placements"`
	GitStatus  string `json:"gitStatus"`
	Files      string `json:"files"`
	Git        string `json:"git"`
	Sync       string `json:"sync"`
	Profile    string `json:"profile"`
	Selection  string `json:"selection"`
	Remotes    string `json:"remotes"`
}

type observedDirectory struct {
	stamp, revision string
	checked         time.Time
}

type workbenchObserver struct {
	mu            sync.Mutex
	last          time.Time
	revisions     WorkbenchRevisions
	directories   [5]observedDirectory
	snapshotStamp string
	snapshot      WorkbenchRevisions
}

// ObserveWorkbench samples private metadata without opening workspace folders
// or entering recovery. A changed snapshot is read once to separate its scopes.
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
		o.snapshotStamp, o.snapshot = "", WorkbenchRevisions{}
		return WorkbenchRevisions{}, nil
	}
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	defer root.Close()
	revisions, err := o.snapshotRevisions(root)
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	policyStamp, err := workbenchPathRevision(root, policyFile, false)
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	if policyStamp != "" {
		revisions.State = domain.Hash([]string{revisions.State, policyStamp})
		revisions.Placements = domain.Hash([]string{revisions.Placements, policyStamp})
	}
	revisions.Profile, err = workbenchPathRevision(root, "github-profile.json", false)
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	// Status writers publish cache files by atomic replacement. The directory
	// identity changes on those writes; a five-second poll needs no cache scan.
	revisions.GitStatus, err = workbenchPathRevision(root, "git-status", true)
	if err != nil {
		return WorkbenchRevisions{}, err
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

func (o *workbenchObserver) snapshotRevisions(root *os.Root) (WorkbenchRevisions, error) {
	stamp, err := workbenchPathRevision(root, "state.json", false)
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	if stamp == o.snapshotStamp {
		return o.snapshot, nil
	}
	if stamp == "" {
		o.snapshotStamp, o.snapshot = "", WorkbenchRevisions{}
		return o.snapshot, nil
	}
	raw, err := read(root, "state.json")
	if err != nil {
		return WorkbenchRevisions{}, err
	}
	var snapshot struct {
		Catalog json.RawMessage `json:"catalog"`
		Local   struct {
			Workspaces json.RawMessage `json:"workspaces"`
		} `json:"localState"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.Catalog == nil || snapshot.Local.Workspaces == nil {
		return WorkbenchRevisions{}, domain.Fail("SCHEMA_INVALID", "The workbench snapshot revisions could not be read.")
	}
	o.snapshotStamp = stamp
	o.snapshot = WorkbenchRevisions{State: stamp,
		Catalog: domain.Digest(snapshot.Catalog), Placements: domain.Digest(snapshot.Local.Workspaces)}
	return o.snapshot, nil
}

func workbenchPathRevision(root *os.Root, path string, directory bool) (string, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return "", domain.Fail("IO_FAILED", "The observation path is unavailable.")
	}
	stamp := historyJournalStamp(root, path, info)
	if stamp == "" {
		stamp = workbenchStamp(info)
	}
	return domain.Digest([]byte(stamp)), nil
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
