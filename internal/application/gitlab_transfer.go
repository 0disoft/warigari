package application

import (
	"context"
	"encoding/json"
	"warigari/internal/adapters/storage"
)

func dispatchGitLabTransfer(ctx context.Context, request Request, store *storage.Store) Result {
	var args struct {
		Repositories []string `json:"repositoryIds"`
		Document     string   `json:"document"`
		Catalog      bool     `json:"catalog"`
		Review       string   `json:"review"`
	}
	raw, _ := json.Marshal(request.Arguments)
	if err := json.Unmarshal(raw, &args); err != nil {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Choose repository IDs and a GitLab mapping document.")
	}
	if request.Command == "workspace.gitlab-export" {
		document, err := store.ExportGitLabTransfer(ctx, request.WorkspaceID, args.Repositories)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, document)
	}
	preview := request.Mode == "plan"
	if (preview && (args.Review != "" || len(args.Repositories) != 0)) ||
		(!preview && (args.Review == "" || len(args.Repositories) == 0)) {
		return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the mappings, then approve explicit repository IDs with the review digest.")
	}
	var review storage.GitLabTransferReview
	var err error
	if args.Catalog {
		review, err = store.ImportCatalogGitLab(ctx, request.WorkspaceID, args.Review, args.Repositories)
	} else {
		review, err = store.ImportGitLabTransfer(ctx, request.WorkspaceID, []byte(args.Document), args.Review, args.Repositories)
	}
	if err != nil {
		result := failResult(request.RequestID, err)
		if len(review.Applied) > 0 {
			result.Status = "partially-succeeded"
			result.Data = review
			result.Errors = append([]Problem{{Code: "PARTIAL_FAILURE", Message: "Some mappings were recorded. Preview the mappings again before retrying."}}, result.Errors...)
		}
		return result
	}
	result := Success(request.RequestID, review)
	if preview {
		result.Status = "planned"
	}
	return result
}
