package application

import (
	"context"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func migrateCatalog(ctx context.Context, request Request, store *storage.Store) Result {
	review, _ := request.Arguments["review"].(string)
	if (request.Mode == "execute") != (review != "") {
		return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the catalog migration and supply its review digest to apply it.")
	}
	migration, err := store.MigrateLocalCatalog(ctx, review)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	result := Success(request.RequestID, migration)
	if request.Mode == "plan" {
		result.Status = "planned"
	}
	return result
}

func changeCatalogSource(ctx context.Context, request Request, store *storage.Store) Result {
	review, _ := request.Arguments["review"].(string)
	if (request.Mode == "execute") != (review != "") {
		return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the repository source and supply its review digest to apply it.")
	}
	readRemote := func(field string) *domain.ProjectRemote {
		remote, ok := request.Arguments[field].(map[string]any)
		if !ok {
			return nil
		}
		provider, _ := remote["provider"].(string)
		project, _ := remote["project"].(string)
		return &domain.ProjectRemote{Provider: provider, Project: project}
	}
	placement, _ := request.Arguments["placementId"].(string)
	share, _ := request.Arguments["shareFrom"].(string)
	change, err := store.ChangeCatalogSource(ctx, request.WorkspaceID, placement, share, readRemote("origin"), readRemote("upstream"), review)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	result := Success(request.RequestID, change)
	if request.Mode == "plan" {
		result.Status = "planned"
	}
	return result
}
