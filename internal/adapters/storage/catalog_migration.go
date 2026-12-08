package storage

import (
	"context"
	"os"

	"warigari/internal/domain"
)

type CatalogMigration struct {
	Review          string `json:"review"`
	PreviousVersion int    `json:"previousVersion"`
	TargetVersion   int    `json:"targetVersion"`
	Placements      int    `json:"placements"`
	Applied         bool   `json:"applied"`
}

type CatalogSourceChange struct {
	Review      string                  `json:"review"`
	PlacementID string                  `json:"placementId"`
	Source      domain.RepositorySource `json:"source"`
	Applied     bool                    `json:"applied"`
}

// ChangeCatalogSource changes only the selected placement association. Editing
// a shared source forks its definition so other placements keep their intent.
func (s *Store) ChangeCatalogSource(ctx context.Context, workspaceID, placementID, sharedPlacementID string, origin, upstream *domain.ProjectRemote, expected string) (CatalogSourceChange, error) {
	var review CatalogSourceChange
	err := s.locked(ctx, expected != "", func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		if !view.Initialized || view.Snapshot.Catalog.Version != 2 {
			return domain.Fail("SCHEMA_UNSUPPORTED", "Migrate the catalog to version 2 before editing repository sources.")
		}
		next := view.Snapshot
		next.Catalog = next.Catalog.Canonical()
		ws, local := next.Find(workspaceID)
		if ws == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
		}
		repo := editRepo(ws, placementID)
		if repo == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The checkout placement was not found.")
		}
		source := domain.RepositorySource{Origin: origin, Upstream: upstream}
		if sharedPlacementID != "" {
			var found *domain.Repository
			for i := range next.Catalog.Workspaces {
				if found = editRepo(&next.Catalog.Workspaces[i], sharedPlacementID); found != nil {
					break
				}
			}
			if found == nil || found.ID == repo.ID {
				return domain.Fail("INVALID_ARGUMENT", "Choose a different existing checkout placement to share its source.")
			}
			source = domain.RepositorySourceFor(*found)
			if source.Origin == nil {
				return domain.Fail("INVALID_ARGUMENT", "The other placement must have a registered remote origin.")
			}
		} else {
			source.ID = domain.StableID("src", domain.Hash([]any{repo.ID, origin, upstream}))
		}
		repo.Source, repo.GitHub = &source, domain.GitHubProjection(source)
		if _, err := s.snapshotBytes(next); err != nil {
			return err
		}
		localRemote, err := readGitLabMapping(root, repo.ID)
		if err != nil {
			return err
		}
		gitlab, err := gitLabForRepository(root, *repo)
		if err != nil {
			return err
		}
		if repo.GitHub != nil && localRemote.Project != "" {
			return domain.Fail("PLAN_BLOCKED", "The device's GitLab mapping conflicts with the proposed GitHub origin.")
		}
		if local != nil {
			if bound := binding(local, repo.ID); bound != nil && !bound.Orphaned {
				checkout, err := os.OpenRoot(local.Root)
				if err != nil {
					return err
				}
				defer checkout.Close()
				if !repositoryBindingVerified(ctx, checkout, bound, *repo, gitlab, nil) {
					return domain.Fail("BINDING_AMBIGUOUS", "The bound checkout does not match the proposed repository origin.")
				}
			}
		}
		review = CatalogSourceChange{Review: domain.Hash([]any{*view.Digest, source, localRemote}), PlacementID: placementID, Source: source}
		if expected == "" {
			return nil
		}
		if expected != review.Review {
			return domain.Fail("PLAN_STALE", "The repository source or local metadata changed after preview.")
		}
		if err := s.guardOperations(root, workspaceID); err != nil {
			return err
		}
		if err := s.commit(root, view, next); err != nil {
			return err
		}
		review.Applied = true
		return nil
	})
	return review, err
}

func (s *Store) MigrateLocalCatalog(ctx context.Context, expected string) (CatalogMigration, error) {
	var review CatalogMigration
	err := s.locked(ctx, expected != "", func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		if !view.Initialized || view.Snapshot.Catalog.Version != 1 {
			return domain.Fail("PLAN_BLOCKED", "An initialized version 1 catalog is required.")
		}
		if view.Snapshot.Local.Sync != nil {
			return domain.Fail("PLAN_BLOCKED", "Use a reviewed sync migration for a connected private catalog.")
		}
		if err := s.guardOperations(root); err != nil {
			return err
		}
		next := view.Snapshot
		next.Catalog = domain.UpgradeCatalog(view.Snapshot.Catalog, nil)
		review = CatalogMigration{PreviousVersion: 1, TargetVersion: 2}
		for _, w := range next.Catalog.Workspaces {
			review.Placements += len(w.Repositories)
		}
		review.Review = domain.Hash([]any{*view.Digest, next.Catalog})
		if expected == "" {
			return nil
		}
		if expected != review.Review {
			return domain.Fail("PLAN_STALE", "The local catalog changed after preview.")
		}
		if err := s.commit(root, view, next); err != nil {
			return err
		}
		review.Applied = true
		return nil
	})
	return review, err
}
