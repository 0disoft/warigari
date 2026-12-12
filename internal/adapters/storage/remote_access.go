package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const remoteAccessLimit = 32

type RemoteAccessItem struct {
	ID         string             `json:"repositoryId"`
	Path       string             `json:"path"`
	State      string             `json:"state"`
	ObservedAt string             `json:"observedAt"`
	Problem    *domain.Diagnostic `json:"problem,omitempty"`
}

type RemoteAccess struct {
	WorkspaceID string             `json:"workspaceId"`
	Transport   string             `json:"transport"`
	Projects    []RemoteAccessItem `json:"projects"`
}

// CheckRemoteAccess explicitly probes only catalog-selected remote identities.
// No checkout is required and no store lock is held during Git transport.
func (s *Store) CheckRemoteAccess(ctx context.Context, workspaceID, transport string, ids []string) (RemoteAccess, error) {
	if transport == "" {
		transport = "https"
	}
	report := RemoteAccess{WorkspaceID: workspaceID, Transport: transport, Projects: []RemoteAccessItem{}}
	if len(ids) == 0 || len(ids) > remoteAccessLimit || (transport != "https" && transport != "ssh") {
		return report, domain.Fail("INVALID_ARGUMENT", "Select up to 32 repositories and use HTTPS or SSH.")
	}
	remotes := make([]*domain.ProjectRemote, len(ids))
	if err := s.locked(ctx, false, func(data *os.Root) error {
		view, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		workspace, _ := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
		}
		repos := make(map[string]domain.Repository, len(workspace.Repositories))
		for _, repo := range workspace.Repositories {
			repos[repo.ID] = repo
		}
		paths := domain.WorkspacePaths(*workspace)
		seen := make(map[string]bool, len(ids))
		for i, id := range ids {
			repo, found := repos[id]
			if !found {
				return domain.Fail("RESOURCE_NOT_FOUND", "A selected repository was not found in this workspace.")
			}
			if seen[id] {
				return domain.Fail("INVALID_ARGUMENT", "Remote access checks cannot repeat a repository ID.")
			}
			seen[id] = true
			item := RemoteAccessItem{ID: id, Path: paths[id]}
			source, err := repositorySource(data, repo)
			if err != nil {
				item.Problem = gitProblem(err)
				if item.Problem.Code != "PLAN_BLOCKED" {
					return err
				}
			} else {
				remotes[i] = source.Origin
			}
			report.Projects = append(report.Projects, item)
		}
		return nil
	}); err != nil {
		return report, err
	}
	tasks := make(chan int, len(remotes))
	for i := range remotes {
		tasks <- i
	}
	close(tasks)
	var workers sync.WaitGroup
	for range min(4, len(remotes)) {
		workers.Go(func() {
			for i := range tasks {
				if ctx.Err() != nil {
					return
				}
				item := &report.Projects[i]
				if item.Problem != nil {
					item.State = "unknown"
				} else {
					item.State = s.probeRemote(ctx, remotes[i], transport)
				}
				item.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return report, domain.Fail("CANCELLED", "The remote access check was cancelled.")
	}
	return report, nil
}

func (s *Store) probeRemote(ctx context.Context, remote *domain.ProjectRemote, transport string) string {
	url := gitremote.ProjectURL(remote, transport)
	if url == "" {
		return "no-remote"
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	directory := s.Directory
	if _, err := os.Stat(directory); errors.Is(err, os.ErrNotExist) {
		directory = filepath.VolumeName(directory) + string(os.PathSeparator)
	}
	err := s.gitClient().CheckRemoteRead(probe, directory, url)
	return remoteAccessState(err, probe.Err())
}

func remoteAccessState(err, contextErr error) string {
	if err == nil {
		return "readable"
	}
	if errors.Is(contextErr, context.DeadlineExceeded) {
		return "connection-failed"
	}
	var fault *domain.Fault
	if errors.As(err, &fault) {
		switch fault.Code {
		case "AUTH_REQUIRED":
			return "authentication-required"
		case "NETWORK_FAILED":
			return "connection-failed"
		case "DEPENDENCY_MISSING":
			return "tool-missing"
		}
	}
	return "unknown"
}
