package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type GitLabMapping struct {
	Version      int    `json:"schemaVersion"`
	RepositoryID string `json:"repositoryId"`
	Project      string `json:"project"`
}

func readGitLabMapping(root *os.Root, id string) (GitLabMapping, error) {
	mapping := GitLabMapping{Version: 1, RepositoryID: id}
	if !restoreRepositoryID.MatchString(id) {
		return mapping, domain.Fail("INVALID_ARGUMENT", "Select a repository ID.")
	}
	if root == nil {
		return mapping, nil
	}
	info, err := root.Lstat("git-remotes")
	if errors.Is(err, os.ErrNotExist) {
		return mapping, nil
	}
	if err != nil {
		return mapping, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return mapping, domain.Fail("IO_FAILED", "The GitLab mapping directory is not a private directory.")
	}
	raw, err := read(root, "git-remotes/"+id+".json")
	if errors.Is(err, os.ErrNotExist) {
		return mapping, nil
	}
	if err != nil {
		return mapping, err
	}
	var recorded GitLabMapping
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if _, err := domain.Parse(raw); err != nil || decoder.Decode(&recorded) != nil ||
		recorded.Version != 1 || recorded.RepositoryID != id || (recorded.Project != "" &&
		(!gitremote.GitLabProject(recorded.Project) || recorded.Project != strings.ToLower(recorded.Project))) {
		return mapping, domain.Fail("SCHEMA_INVALID", "The device's GitLab project mapping is unreadable or unsupported.")
	}
	return recorded, nil
}

// GitLabProject observes a device-only remote or replaces it after comparing the reviewed value.
func (s *Store) GitLabProject(ctx context.Context, workspaceID, repositoryID string, desired, expected *string) (GitLabMapping, error) {
	var mapping GitLabMapping
	err := s.locked(ctx, desired != nil, func(data *os.Root) error {
		view, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
		}
		repo := editRepo(workspace, repositoryID)
		if repo == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found in this workspace.")
		}
		if repo.GitHub != nil {
			return domain.Fail("INVALID_ARGUMENT", "GitHub catalog identities cannot have a GitLab mapping.")
		}
		mapping, err = readGitLabMapping(data, repositoryID)
		if err != nil || desired == nil {
			return err
		}
		next := strings.ToLower(*desired)
		if expected == nil || (next != "" && !gitremote.GitLabProject(next)) {
			return domain.Fail("INVALID_ARGUMENT", "Use a GitLab.com namespace/project path and its last observed value.")
		}
		if next == mapping.Project {
			return nil
		}
		if *expected != mapping.Project {
			return domain.Fail("PLAN_STALE", "The device's GitLab mapping changed. Read it again.")
		}
		if err := s.guardOperations(data, workspaceID); err != nil {
			return err
		}
		if !matchesGitLabCheckout(ctx, local, *repo, next) {
			return domain.Fail("BINDING_AMBIGUOUS", "The bound checkout does not match this GitLab project.")
		}
		mapping.Project = next
		return writeGitLabMapping(data, mapping)
	})
	return mapping, err
}

func matchesGitLabCheckout(ctx context.Context, local *domain.LocalWorkspace, repo domain.Repository, project string) bool {
	if local == nil || project == "" {
		return true
	}
	bound := binding(local, repo.ID)
	if bound == nil || bound.Orphaned {
		return true
	}
	root, err := os.OpenRoot(local.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	return repositoryBindingVerified(ctx, root, bound, repo, project, nil)
}

func repositoryBindingVerified(ctx context.Context, root *os.Root, bound *domain.Binding, repo domain.Repository, gitlab string, cache *discovery.GitConfigCache) bool {
	if bound == nil || bound.Orphaned || !placementIdentityVerified(root, bound) {
		return false
	}
	seen, err := cache.Observe(ctx, root, bound.ActualPath)
	return err == nil && matchesDirectoryDigest(bound, seen.DirectoryIdentity) && observedRemoteMatches(seen, repo, gitlab)
}

func writeGitLabMapping(data *os.Root, mapping GitLabMapping) error {
	raw, err := domain.Encode(mapping)
	if err != nil {
		return err
	}
	if err := directory(data, "git-remotes"); err != nil {
		return err
	}
	return atomic(data, "git-remotes/"+mapping.RepositoryID+".json", raw)
}

func gitLabForRepository(root *os.Root, repo domain.Repository) (string, error) {
	if repo.GitHub != nil {
		return "", nil
	}
	mapping, err := readGitLabMapping(root, repo.ID)
	if err == nil && repo.Source != nil && repo.Source.Origin != nil && repo.Source.Origin.Provider == "gitlab" {
		shared := repo.Source.Origin.Project
		if mapping.Project != "" && mapping.Project != shared {
			return "", domain.Fail("PLAN_BLOCKED", "The local GitLab mapping conflicts with the shared repository source.")
		}
		return shared, nil
	}
	return mapping.Project, err
}

func observedRemoteMatches(seen discovery.Candidate, repo domain.Repository, gitlab string) bool {
	if seen.Kind != "repository" {
		return false
	}
	if gitlab != "" {
		return seen.MatchesGitLab(gitlab)
	}
	return seen.MatchesGitHub(repo.GitHub)
}
