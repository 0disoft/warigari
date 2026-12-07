package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
)

func restoreManifestRequest(ctx context.Context, request Request, store *storage.Store) Result {
	if request.Command == "workspace.restore-manifest" {
		var ids []string
		raw, _ := json.Marshal(request.Arguments["repositoryIds"])
		if err := json.Unmarshal(raw, &ids); err != nil {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Select repositories to capture.")
		}
		result, err := store.CaptureRestoreManifest(ctx, request.WorkspaceID, ids)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, result)
	}
	var manifest storage.RestoreManifest
	raw, _ := json.Marshal(request.Arguments["manifest"])
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Use a versioned restore manifest.")
	}
	rows, err := store.ReviewPinnedRestore(ctx, request.WorkspaceID, manifest)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, map[string]any{"entries": rows})
}
