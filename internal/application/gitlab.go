package application

import (
	"context"
	"warigari/internal/adapters/storage"
)

func repositoryGitLab(ctx context.Context, r Request, store *storage.Store) Result {
	id, _ := r.Arguments["repositoryId"].(string)
	var project, expected *string
	if r.Command == "repo.set-gitlab" {
		next, _ := r.Arguments["project"].(string)
		observed, _ := r.Arguments["expectedProject"].(string)
		project, expected = &next, &observed
	}
	mapping, err := store.GitLabProject(ctx, r.WorkspaceID, id, project, expected)
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, mapping)
}
