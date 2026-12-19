package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func (s *Store) RepositoryDirectory(ctx context.Context, workspaceID, repositoryID string) (string, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return "", err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	if workspace == nil || !slices.ContainsFunc(workspace.Repositories, func(repo domain.Repository) bool {
		return repo.ID == repositoryID
	}) {
		return "", domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found in the selected workspace.")
	}
	unavailable := domain.Fail("BINDING_AMBIGUOUS", "The repository folder is missing or its local binding could not be verified. Refresh project paths.")
	if local == nil || !filepath.IsAbs(local.Root) {
		return "", unavailable
	}
	b := binding(local, repositoryID)
	if b == nil || b.Orphaned || b.Kind != "repository" || fileops.Relative(b.ActualPath, false) != nil {
		return "", unavailable
	}
	root, err := os.OpenRoot(local.Root)
	if err != nil {
		return "", unavailable
	}
	defer root.Close()
	if !placementIdentityVerified(root, b) {
		return "", unavailable
	}
	return filepath.Join(local.Root, filepath.FromSlash(b.ActualPath)), nil
}

func (s *Store) Catalog(ctx context.Context, workspaceID string) (map[string]any, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	w, local := view.Snapshot.Find(workspaceID)
	if w == nil || local == nil {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
	}
	desired := domain.WorkspacePaths(*w)
	workspaceRoot, rootErr := os.OpenRoot(local.Root)
	if rootErr == nil {
		defer workspaceRoot.Close()
	}
	categories := []any{}
	repositories := []any{}
	orphans := []domain.Binding{}
	bindings := make(map[string]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindings[b.EntityID] = b
		if b.Orphaned {
			orphans = append(orphans, *b)
		}
	}
	data := func(id string) map[string]any {
		b := bindings[id]
		p := recordedProjectPlacement(id, desired[id], b, local)
		verified := placementIdentityVerified(workspaceRoot, b)
		return map[string]any{"id": id, "desiredPath": p.DesiredPath, "actualPath": p.ActualPath,
			"identityVerified": verified, "unapplied": p.Unapplied || !verified}
	}
	for _, c := range w.Categories {
		row := data(c.ID)
		row["name"] = c.Name
		row["parentId"] = c.ParentID
		categories = append(categories, row)
	}
	for _, r := range w.Repositories {
		row := data(r.ID)
		row["directoryName"] = r.DirectoryName
		row["categoryId"] = r.CategoryID
		row["github"] = r.GitHub
		if len(r.Tags) > 0 {
			row["tags"] = r.Tags
		}
		if r.Description != "" {
			row["description"] = r.Description
		}
		repositories = append(repositories, row)
	}
	return map[string]any{"workspaceId": w.ID, "name": w.Name, "root": local.Root, "catalogRevision": view.Snapshot.CatalogRevision(), "localRevision": view.Snapshot.Local.Revision, "categories": categories, "repositories": repositories, "orphanBindings": orphans}, nil
}
