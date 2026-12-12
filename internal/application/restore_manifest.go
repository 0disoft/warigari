package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
)

func restoreManifestRequest(ctx context.Context, request Request, store *storage.Store) Result {
	if request.Command == "workspace.restore-manifest" || request.Command == "workspace.restore-capture" {
		var ids []string
		raw, _ := json.Marshal(request.Arguments["repositoryIds"])
		if err := json.Unmarshal(raw, &ids); err != nil {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Select repositories to capture.")
		}
		transport, _ := request.Arguments["transport"].(string)
		if request.Command == "workspace.restore-capture" {
			result, err := store.CaptureRestore(ctx, request.WorkspaceID, ids, transport)
			if err != nil {
				return failResult(request.RequestID, err)
			}
			return Success(request.RequestID, result)
		}
		result, err := store.CaptureRestoreManifestWithTransport(ctx, request.WorkspaceID, ids, transport)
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

func handoffArguments(request Request) ([]string, string) {
	var ids []string
	raw, _ := json.Marshal(request.Arguments["repositoryIds"])
	_ = json.Unmarshal(raw, &ids)
	transport, _ := request.Arguments["transport"].(string)
	return ids, transport
}
