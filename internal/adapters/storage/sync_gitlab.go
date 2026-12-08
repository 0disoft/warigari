package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const catalogGitLabFile = "gitlab-mappings.json"
const catalogGitLabSchema = "catalog-gitlab-mappings"

type CatalogGitLabEntry struct {
	GitLabTransferEntry
	WorkspaceID string `json:"workspaceId"`
}

type catalogGitLabDocument struct {
	Format  string               `json:"format"`
	Version int                  `json:"schemaVersion"`
	Entries []CatalogGitLabEntry `json:"entries"`
}

func catalogGitLabWorkspaces(catalog domain.Catalog) map[string]string {
	result := make(map[string]string)
	for _, workspace := range catalog.Workspaces {
		for _, repo := range workspace.Repositories {
			if repo.GitHub == nil {
				result[repo.ID] = workspace.ID
			}
		}
	}
	return result
}

func selectedCatalogGitLab(root *os.Root, p SyncPlan) ([]CatalogGitLabEntry, error) {
	var ids []string
	if p.Arguments["gitLabRepositoryIds"] == nil {
		return nil, nil
	}
	data, err := json.Marshal(p.Arguments["gitLabRepositoryIds"])
	if err != nil || json.Unmarshal(data, &ids) != nil || len(ids) == 0 {
		return nil, domain.Fail("INVALID_ARGUMENT", "Select GitLab repository IDs to share.")
	}
	workspaces := catalogGitLabWorkspaces(p.Before.Catalog)
	slices.Sort(ids)
	entries := make([]CatalogGitLabEntry, 0, len(ids))
	for _, id := range ids {
		if workspaces[id] == "" {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "A selected GitLab repository was not found in the local catalog.")
		}
		mapping, err := readGitLabMapping(root, id)
		if err != nil {
			return nil, err
		}
		if mapping.Project == "" {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "A selected repository has no local GitLab mapping.")
		}
		entries = append(entries, CatalogGitLabEntry{GitLabTransferEntry: GitLabTransferEntry{RepositoryID: id, Project: mapping.Project}, WorkspaceID: workspaces[id]})
	}
	return entries, nil
}

func validCatalogGitLabEntries(entries []CatalogGitLabEntry) bool {
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if seen[entry.RepositoryID] || !gitremote.GitLabProject(entry.Project) || entry.Project != strings.ToLower(entry.Project) {
			return false
		}
		seen[entry.RepositoryID] = true
	}
	return true
}

func validateCatalogGitLabPlan(p SyncPlan) error {
	var ids []string
	if value := p.Arguments["gitLabRepositoryIds"]; value != nil {
		raw, _ := json.Marshal(value)
		if json.Unmarshal(raw, &ids) != nil {
			return domain.Fail("SCHEMA_INVALID", "Invalid GitLab upload selection.")
		}
	}
	if len(ids) == 0 && len(p.GitLabMappings) == 0 {
		return nil
	}
	if p.Command != "sync.upload" || len(ids) != len(p.GitLabMappings) || !validCatalogGitLabEntries(p.GitLabMappings) {
		return domain.Fail("SCHEMA_INVALID", "The GitLab mappings do not match the upload selection.")
	}
	slices.Sort(ids)
	workspaces := catalogGitLabWorkspaces(p.Before.Catalog)
	var targets map[string]string
	if p.State == "ready" {
		targets = catalogGitLabWorkspaces(p.Target)
	}
	for i, entry := range p.GitLabMappings {
		if ids[i] != entry.RepositoryID || workspaces[entry.RepositoryID] != entry.WorkspaceID || entry.WorkspaceID == "" {
			return domain.Fail("SCHEMA_INVALID", "The selected mappings do not match the local catalog.")
		}
		if targets != nil && targets[entry.RepositoryID] != entry.WorkspaceID {
			return domain.Fail("PLAN_BLOCKED", "A selected GitLab repository is missing or changed identity in the merged catalog. Review the upload without that selection.")
		}
	}
	return nil
}

func (s *Store) readCatalogGitLab(ctx context.Context, cache, head string) (catalogGitLabDocument, error) {
	document := catalogGitLabDocument{Format: "warigari." + catalogGitLabSchema, Version: 1, Entries: []CatalogGitLabEntry{}}
	if head == "" {
		return document, nil
	}
	entry, err := s.gitClient().CatalogGit(ctx, cache, "ls-tree", head, "--", catalogGitLabFile)
	if err != nil || len(entry) == 0 {
		return document, err
	}
	fields := strings.Fields(string(entry))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || fields[3] != catalogGitLabFile || !objectID.MatchString(fields[2]) {
		return document, domain.Fail("SCHEMA_INVALID", "The GitLab mappings file must be an ordinary non-executable blob.")
	}
	raw, err := s.gitClient().CatalogGit(ctx, cache, "cat-file", "blob", fields[2])
	if err != nil {
		return document, err
	}
	if err := s.checkDocument(catalogGitLabSchema, raw); err != nil {
		return document, err
	}
	if json.Unmarshal(raw, &document) != nil || !validCatalogGitLabEntries(document.Entries) {
		return document, domain.Fail("SCHEMA_INVALID", "GitLab mappings require unique repository IDs and canonical GitLab.com project paths.")
	}
	return document, nil
}

func (s *Store) mergeCatalogGitLab(ctx context.Context, cache, head string, selected []CatalogGitLabEntry) ([]byte, error) {
	document, err := s.readCatalogGitLab(ctx, cache, head)
	if err != nil {
		return nil, err
	}
	indices := make(map[string]int, len(document.Entries))
	for i, entry := range document.Entries {
		indices[entry.RepositoryID] = i
	}
	for _, entry := range selected {
		if i, ok := indices[entry.RepositoryID]; ok {
			if document.Entries[i].WorkspaceID != entry.WorkspaceID {
				return nil, domain.Fail("PLAN_BLOCKED", "A shared GitLab mapping belongs to a different workspace.")
			}
			document.Entries[i] = entry
		} else {
			document.Entries = append(document.Entries, entry)
		}
	}
	slices.SortFunc(document.Entries, func(a, b CatalogGitLabEntry) int {
		return strings.Compare(a.RepositoryID, b.RepositoryID)
	})
	raw, err := domain.Encode(document)
	if err != nil {
		return nil, err
	}
	return raw, s.checkDocument(catalogGitLabSchema, raw)
}

func (s *Store) ImportCatalogGitLab(ctx context.Context, workspaceID, expected string, approved []string) (GitLabTransferReview, error) {
	var empty GitLabTransferReview
	view, err := s.Load(ctx)
	if err != nil {
		return empty, err
	}
	connection := view.Snapshot.Local.Sync
	if connection == nil || connection.RemoteRevision == nil || view.Snapshot.SyncBase == nil {
		return empty, domain.Fail("USER_SELECTION_REQUIRED", "Download the private catalog before reviewing its GitLab mappings.")
	}
	if err := s.syncAccess(ctx, *connection, false); err != nil {
		return empty, err
	}
	lease, cache, err := s.syncCache(ctx)
	if err != nil {
		return empty, err
	}
	head, remote, present, err := s.observeCatalog(ctx, cache, *connection, "")
	var document catalogGitLabDocument
	if err == nil {
		if !present || "git:"+head != *connection.RemoteRevision {
			err = domain.Fail("PLAN_STALE", "Download the current catalog revision before reviewing its GitLab mappings.")
		} else {
			document, err = s.readCatalogGitLab(ctx, cache, head)
		}
	}
	_ = lease.Close()
	if err != nil {
		return empty, err
	}
	remoteWorkspaces := catalogGitLabWorkspaces(remote)
	entries := []GitLabTransferEntry{}
	for _, entry := range document.Entries {
		if entry.WorkspaceID == workspaceID && remoteWorkspaces[entry.RepositoryID] == workspaceID {
			entries = append(entries, entry.GitLabTransferEntry)
		}
	}
	if len(entries) == 0 {
		return empty, domain.Fail("RESOURCE_NOT_FOUND", "The accepted catalog has no shared GitLab mappings for this workspace.")
	}
	return s.reviewGitLabTransfer(ctx, workspaceID, entries, domain.Hash(document), expected, approved, domain.Hash(connection))
}

func matchesCatalogGitLabCheckout(ctx context.Context, local *domain.LocalWorkspace, repo domain.Repository, path, project string) bool {
	if local == nil {
		return true
	}
	root, err := os.OpenRoot(local.Root)
	if err != nil {
		return false
	}
	defer root.Close()
	if bound := binding(local, repo.ID); bound != nil {
		return repositoryBindingVerified(ctx, root, bound, repo, project, nil)
	}
	if err := discovery.NoLinks(root, path, true); errors.Is(err, os.ErrNotExist) {
		return true
	} else if err != nil {
		return false
	}
	var cache *discovery.GitConfigCache
	seen, err := cache.Observe(ctx, root, path)
	return err == nil && observedRemoteMatches(seen, repo, project)
}
