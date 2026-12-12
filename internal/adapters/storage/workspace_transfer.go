package storage

import (
	"context"
	"os"
	"slices"

	"warigari/internal/domain"
)

func (s *Store) ExportWorkspace(ctx context.Context, workspaceID, categoryID string) (domain.WorkspaceTransfer, error) {
	var result domain.WorkspaceTransfer
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		workspace, _ := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select an existing workspace to export.")
		}
		result, err = domain.ExportWorkspace(*workspace, categoryID)
		return err
	})
	return result, err
}

func (s *Store) ImportWorkspace(ctx context.Context, raw []byte, expected string) (domain.WorkspaceImportReview, error) {
	workspace, err := domain.DecodeWorkspaceTransfer(raw, s.Validator)
	if err != nil {
		return domain.WorkspaceImportReview{}, err
	}
	return s.importWorkspace(ctx, workspace, domain.Digest(raw), expected)
}

func (s *Store) importWorkspace(ctx context.Context, workspace domain.Workspace, digest, expected string) (domain.WorkspaceImportReview, error) {
	var review domain.WorkspaceImportReview
	err := s.locked(ctx, expected != "", func(root *os.Root) error {
		view, err := s.loadBase(root, expected != "")
		if err != nil {
			return err
		}
		next, proposed, err := s.previewWorkspaceImport(view, workspace, digest)
		if err != nil {
			return err
		}
		review = proposed
		if expected == "" {
			return nil
		}
		if expected != review.Review {
			return domain.Fail("PLAN_STALE", "The transfer file or current workspace state changed. Review the import again.")
		}
		if len(review.Conflicts) != 0 {
			return domain.Fail("PLAN_BLOCKED", "Resolve the workspace import conflicts before applying this document.")
		}
		if !review.Created && review.Categories == 0 && review.Repositories == 0 {
			review.Applied = true
			return nil
		}
		if err := s.guardOperations(root, workspace.ID); err != nil {
			return err
		}
		target := view.Snapshot
		if !view.Initialized {
			id, err := s.Seed(root, true)
			if err != nil {
				return err
			}
			target = domain.Empty(id)
		}
		target.Catalog = next
		if err := s.commit(root, view, target); err != nil {
			return err
		}
		review.Applied = true
		return nil
	})
	return review, err
}

func (s *Store) previewWorkspaceImport(view View, workspace domain.Workspace, digest string) (domain.Catalog, domain.WorkspaceImportReview, error) {
	catalog := view.Snapshot.Catalog
	base := ""
	if view.Initialized {
		base = *view.Digest
	} else {
		catalog = domain.EmptyCatalog()
	}
	if slices.ContainsFunc(workspace.Repositories, func(repo domain.Repository) bool { return repo.Source != nil }) {
		if catalog.Version == 1 && view.Initialized {
			return domain.Catalog{}, domain.WorkspaceImportReview{}, domain.Fail("SCHEMA_UNSUPPORTED", "Migrate this catalog to version 2 before importing repository sources.")
		}
		catalog.Version = 2
	}
	next, proposed := domain.ReviewWorkspaceImport(catalog, workspace)
	proposed.Review = domain.Hash([]string{base, digest})
	if len(proposed.Conflicts) == 0 {
		if err := s.Validator.CheckTyped("catalog", next, nil); err != nil {
			return domain.Catalog{}, proposed, err
		}
	}
	return next, proposed, nil
}
