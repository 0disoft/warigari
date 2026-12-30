package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
)

func (s *Service) RestoreProjects(ctx context.Context, id, workspace string, expected *string, ids []string) Result {
	return s.restoreProjects(ctx, id, workspace, expected, ids, false)
}

func (s *Service) RestoreProjectMetadata(ctx context.Context, id, workspace string, expected *string, ids []string) Result {
	return s.restoreProjects(ctx, id, workspace, expected, ids, true)
}

func (s *Service) restoreProjects(ctx context.Context, id, workspace string, expected *string, ids []string, metadataOnly bool) Result {
	if expected != nil && *expected != "" && !sha256Revision.MatchString(*expected) {
		return Failure(id, "INVALID_ARGUMENT", "Use the revision returned by the restore selection read.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	read := store.RestoreProjects
	if metadataOnly {
		read = store.RestoreProjectMetadata
	}
	result, err := read(ctx, workspace, expected, ids)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, result)
}

func (s *Service) RestoreInventory(ctx context.Context, workspace, search string, page int, onlySelected bool, ids []string) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.RestoreInventory(ctx, workspace, search, page, onlySelected, ids)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, result)
}

func (s *Service) ReviewSavedRestore(ctx context.Context, workspace, revision string) Result {
	id := ID("req")
	if !sha256Revision.MatchString(revision) {
		return Failure(id, "INVALID_ARGUMENT", "Save a restore selection, then use its observed revision.")
	}
	return s.reviewRestore(ctx, id, workspace, revision, nil)
}

func (s *Service) dispatchRestoreReview(ctx context.Context, request Request) Result {
	var args struct {
		Revision      string                   `json:"selectionRevision"`
		RepositoryIDs []string                 `json:"repositoryIds"`
		Manifest      *storage.RestoreManifest `json:"manifest"`
		PreferredOnly bool                     `json:"preferredOnly"`
	}
	raw, _ := json.Marshal(request.Arguments)
	if err := json.Unmarshal(raw, &args); err != nil {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Choose a saved selection revision or explicit repository IDs.")
	}
	if request.Command == "workspace.restore-overview" {
		store, err := s.stateStore()
		if err != nil {
			return failResult(request.RequestID, err)
		}
		var view storage.RestoreOverview
		if args.Manifest != nil {
			view, err = store.ReviewPinnedRestoreOverview(ctx, request.WorkspaceID, *args.Manifest)
		} else {
			view, err = store.ReviewRestoreOverview(ctx, request.WorkspaceID, args.Revision, args.RepositoryIDs, args.PreferredOnly)
		}
		if err != nil {
			return failResult(request.RequestID, err)
		}
		include, _ := request.Arguments["includeCheckoutHeads"].(bool)
		projectCheckoutHeads(view, include)
		return Success(request.RequestID, view)
	}
	if request.Command == "workspace.restore-next" {
		store, err := s.stateStore()
		if err != nil {
			return failResult(request.RequestID, err)
		}
		if args.Manifest != nil {
			result, err := store.NextPinnedRestoreActions(ctx, request.WorkspaceID, *args.Manifest)
			if err != nil {
				return failResult(request.RequestID, err)
			}
			return Success(request.RequestID, result)
		}
		review := store.NextRestoreActions
		if args.PreferredOnly {
			review = store.NextPreferredRestoreActions
		}
		result, err := review(ctx, request.WorkspaceID, args.Revision, args.RepositoryIDs)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, result)
	}
	return s.reviewRestore(ctx, request.RequestID, request.WorkspaceID, args.Revision, args.RepositoryIDs)
}

func (s *Service) reviewRestore(ctx context.Context, id, workspace, revision string, ids []string) Result {
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.ReviewRestore(ctx, workspace, revision, ids)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, result)
}

func projectCheckoutHeads(view storage.RestoreOverview, include bool) {
	if include {
		return
	}
	for i := range view.Rows {
		view.Rows[i].CheckoutHeads = nil
	}
}
