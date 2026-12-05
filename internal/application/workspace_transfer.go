package application

import (
	"context"
	"regexp"
)

func (s *Service) ExportWorkspace(ctx context.Context, id, workspaceID, categoryID string) Result {
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.ExportWorkspace(ctx, workspaceID, categoryID)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, result)
}

func (s *Service) ImportWorkspace(ctx context.Context, id string, raw []byte, review string) Result {
	if review != "" && !sha256Revision.MatchString(review) {
		return Failure(id, "INVALID_ARGUMENT", "Use the review digest returned by the import preview.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.ImportWorkspace(ctx, raw, review)
	if err != nil {
		return failResult(id, err)
	}
	response := Success(id, result)
	if !result.Applied {
		response.Status = "planned"
	}
	return response
}

var sha256Revision = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
