package storage

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const remoteAccessLimit = 32

type RemoteAccessItem struct {
	ID         string `json:"repositoryId"`
	Path       string `json:"path"`
	State      string `json:"state"`
	ObservedAt string `json:"observedAt"`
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
	urls := make([]string, len(ids))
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
			gitlab, err := gitLabForRepository(data, repo)
			if err != nil {
				return err
			}
			urls[i] = gitremote.CloneURL(repo.GitHub, gitlab, transport)
			report.Projects = append(report.Projects, RemoteAccessItem{ID: id, Path: paths[id]})
		}
		return nil
	}); err != nil {
		return report, err
	}
	client := s.gitClient()
	tasks := make(chan int, len(urls))
	for i := range urls {
		tasks <- i
	}
	close(tasks)
	var workers sync.WaitGroup
	for range min(4, len(urls)) {
		workers.Go(func() {
			for i := range tasks {
				if ctx.Err() != nil {
					return
				}
				status := "no-remote"
				if urls[i] != "" {
					probe, cancel := context.WithTimeout(ctx, 10*time.Second)
					err := client.CheckRemoteRead(probe, s.Directory, urls[i])
					status = remoteAccessState(err, probe.Err())
					cancel()
				}
				report.Projects[i].State = status
				report.Projects[i].ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return report, domain.Fail("CANCELLED", "The remote access check was cancelled.")
	}
	return report, nil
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
