package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
)

type ReposExport struct {
	Document string `json:"document"`
}

func reposRequest(ctx context.Context, request Request, store *storage.Store) Result {
	if request.Command == "workspace.repos-export" {
		var ids []string
		raw, _ := json.Marshal(request.Arguments["repositoryIds"])
		if err := json.Unmarshal(raw, &ids); err != nil {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Select repositories to export.")
		}
		document, err := store.ExportRepos(ctx, request.WorkspaceID, ids)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, ReposExport{Document: document})
	}
	document, _ := request.Arguments["document"].(string)
	observed, _ := request.Arguments["review"].(string)
	if (request.Mode == "execute") != (observed != "") {
		return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the .repos file, then explicitly approve its review.")
	}
	result, err := store.ImportRepos(ctx, request.WorkspaceID, document, observed)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	response := Success(request.RequestID, result)
	if request.Mode == "plan" {
		response.Status = "planned"
	}
	return response
}
