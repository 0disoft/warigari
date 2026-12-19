package application

import (
	"context"
	"warigari/internal/adapters/storage"
)

func restoreProgressRequest(ctx context.Context, request Request, store *storage.Store) Result {
	revision, _ := request.Arguments["selectionRevision"].(string)
	progress, err := store.RestoreProgress(ctx, request.WorkspaceID, revision)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, progress)
}

func restoreOutcomeRequest(ctx context.Context, request Request, store *storage.Store) Result {
	planID, _ := request.Arguments["planId"].(string)
	outcome, err := store.RestoreOutcome(ctx, request.WorkspaceID, planID)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, outcome)
}

func applyRestoreRequest(ctx context.Context, request Request, store *storage.Store, digest string) Result {
	planID, _ := request.Arguments["planId"].(string)
	revision, _ := request.Arguments["selectionRevision"].(string)
	if err := store.RecordRestoreApproval(ctx, request.WorkspaceID, revision, planID); err != nil {
		return failResult(request.RequestID, err)
	}
	request.Command = "plan.apply"
	request.Arguments = map[string]any{"planId": planID}
	return dispatchPlan(ctx, request, store, digest)
}
