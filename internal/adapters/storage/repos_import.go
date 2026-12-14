package storage

import (
	"context"
	"os"
	"path"
	"strings"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type ReposConflict struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type ReposImport struct {
	Review       string           `json:"review"`
	Applied      bool             `json:"applied"`
	Categories   int              `json:"categories"`
	Repositories int              `json:"repositories"`
	Existing     int              `json:"existing"`
	Conflicts    []ReposConflict  `json:"conflicts"`
	Manifest     *RestoreManifest `json:"manifest"`
}

func (s *Store) ExportRepos(ctx context.Context, workspaceID string, ids []string) (string, error) {
	manifest, err := s.CaptureRestoreManifest(ctx, workspaceID, ids)
	if err != nil {
		return "", err
	}
	return encodeRepos(manifest)
}

func (s *Store) ImportRepos(ctx context.Context, workspaceID, input, expected string) (ReposImport, error) {
	var result ReposImport
	entries, err := parseRepos(input)
	if err != nil {
		return result, err
	}
	err = s.locked(ctx, expected != "", func(data *os.Root) error {
		view, err := s.loadBase(data, expected != "")
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		workspace, _ := target.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Choose the existing workspace to receive these .repos entries.")
		}
		proposed, mappings, err := reviewReposEntries(data, workspace, entries, target.Catalog)
		if err != nil {
			return err
		}
		proposed.Review = domain.Hash([]string{*view.Digest, domain.Digest([]byte(input)), domain.Hash(proposed)})
		result = proposed
		if len(result.Conflicts) == 0 {
			if err := s.Validator.CheckTyped("catalog", target.Catalog, nil); err != nil {
				return err
			}
		}
		if expected == "" {
			return nil
		}
		if expected != result.Review {
			return domain.Fail("PLAN_STALE", "The .repos file or its catalog and remote mappings changed. Preview the import again.")
		}
		if len(result.Conflicts) != 0 {
			return domain.Fail("PLAN_BLOCKED", "Resolve the path and remote conflicts before importing this file.")
		}
		if result.Repositories > 0 {
			if err := s.guardOperations(data, workspaceID); err != nil {
				return err
			}
			// These mappings belong to new, deterministic IDs. An interrupted write
			// can be retried without exposing any new entry until the catalog commits.
			for _, mapping := range mappings {
				if err := writeGitLabMapping(data, mapping); err != nil {
					return err
				}
			}
			if err := s.commit(data, view, target); err != nil {
				return err
			}
		}
		result.Applied = true
		return nil
	})
	return result, err
}

type reposPlacement struct {
	id         string
	path       string
	repository *domain.Repository
}

func reviewReposEntries(data *os.Root, workspace *domain.Workspace, entries []RestorePin, catalog domain.Catalog) (ReposImport, []GitLabMapping, error) {
	review := ReposImport{Conflicts: []ReposConflict{}, Manifest: &RestoreManifest{
		Format: restoreManifestFormat, Version: 1, Entries: []RestorePin{},
	}}
	used := reposIDs{}
	for _, w := range catalog.Workspaces {
		for _, c := range w.Categories {
			used[c.ID] = true
		}
		for _, r := range w.Repositories {
			used[r.ID] = true
		}
	}
	placements := map[string]reposPlacement{}
	current := domain.WorkspacePaths(*workspace)
	for _, category := range workspace.Categories {
		folder := current[category.ID]
		placements[domain.Fold(folder)] = reposPlacement{id: category.ID, path: folder}
	}
	for _, entry := range workspace.Repositories {
		folder := current[entry.ID]
		placements[domain.Fold(folder)] = reposPlacement{id: entry.ID, path: folder, repository: &entry}
	}
	var mappings []GitLabMapping
	for _, entry := range entries {
		original := entry.Path
		key := domain.Fold(original)
		if found, ok := placements[key]; ok {
			if found.repository == nil {
				review.Conflicts = append(review.Conflicts, ReposConflict{original, "category-at-path"})
				continue
			}
			gitlab, err := gitLabForRepository(data, *found.repository)
			if err != nil {
				return review, nil, err
			}
			if gitremote.Key(found.repository.GitHub, gitlab) != entry.Remote {
				review.Conflicts = append(review.Conflicts, ReposConflict{original, "different-remote"})
				continue
			}
			entry.RepositoryID, entry.Path = found.id, found.path
			review.Existing++
			review.Manifest.Entries = append(review.Manifest.Entries, entry)
			continue
		}
		parent, conflict := reposParent(workspace, placements, used, path.Dir(original), &review.Categories)
		if conflict {
			review.Conflicts = append(review.Conflicts, ReposConflict{original, "repository-at-parent"})
			continue
		}
		if parent.id != "" {
			entry.Path = path.Join(parent.path, path.Base(original))
		}
		entry.RepositoryID = used.allocate("repo", workspace.ID, key, entry.Remote)
		github, gitlab := restoreRemoteParts(entry.Remote)
		repo := domain.Repository{ID: entry.RepositoryID, DirectoryName: path.Base(original), GitHub: github}
		if parent.id != "" {
			repo.CategoryID = &parent.id
		}
		if gitlab != "" {
			mapping, err := readGitLabMapping(data, repo.ID)
			if err != nil {
				return review, nil, err
			}
			if mapping.Project != "" && mapping.Project != gitlab {
				review.Conflicts = append(review.Conflicts, ReposConflict{original, "different-remote"})
				continue
			}
			if mapping.Project == "" {
				mapping.Project = gitlab
				mappings = append(mappings, mapping)
			}
		}
		workspace.Repositories = append(workspace.Repositories, repo)
		placements[key] = reposPlacement{id: repo.ID, path: entry.Path, repository: &repo}
		review.Repositories++
		review.Manifest.Entries = append(review.Manifest.Entries, entry)
	}
	if len(review.Manifest.Entries) == 0 {
		review.Manifest = nil
	}
	return review, mappings, nil
}

func reposParent(workspace *domain.Workspace, placements map[string]reposPlacement, used reposIDs, desired string, count *int) (reposPlacement, bool) {
	if desired == "." {
		return reposPlacement{}, false
	}
	prefix := ""
	parent := reposPlacement{}
	for segment := range strings.SplitSeq(desired, "/") {
		prefix = path.Join(prefix, segment)
		key := domain.Fold(prefix)
		if existing, ok := placements[key]; ok {
			if existing.repository != nil {
				return reposPlacement{}, true
			}
			parent = existing
			continue
		}
		id := used.allocate("cat", workspace.ID, key, "")
		category := domain.Category{ID: id, Name: segment}
		if parent.id != "" {
			parentID := parent.id
			category.ParentID = &parentID
		}
		workspace.Categories = append(workspace.Categories, category)
		parent = reposPlacement{id: id, path: path.Join(parent.path, segment)}
		placements[key] = parent
		*count = *count + 1
	}
	return parent, false
}

type reposIDs map[string]bool

func (used reposIDs) allocate(kind, workspace, folded, remote string) string {
	// A renamed placement keeps its ID. Keep the original candidate stable
	// for free paths and resolve collisions identically on preview and apply.
	id := domain.StableID(kind, []string{kind, workspace, folded, remote})
	for used[id] {
		id = domain.StableID(kind, id)
	}
	used[id] = true
	return id
}
