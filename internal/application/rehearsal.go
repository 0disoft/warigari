package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func (s *Service) workspaceRehearsal(ctx context.Context, request Request, store *storage.Store) Result {
	var options storage.RehearsalOptions
	raw, _ := json.Marshal(request.Arguments)
	if err := json.Unmarshal(raw, &options); err != nil {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Choose a workspace and optional rehearsal settings.")
	}
	return s.rehearsal(ctx, request.RequestID, request.WorkspaceID, nil, options, store)
}

func (s *Service) RehearseBundle(ctx context.Context, id string, raw []byte, options storage.RehearsalOptions) Result {
	if len(raw) == 0 || len(raw) > domain.MaxDocumentBytes {
		return Failure(id, "SCHEMA_INVALID", "Provide a readable workspace bundle of at most 8 MiB.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	return s.rehearsal(ctx, id, "", raw, options, store)
}

func (s *Service) rehearsal(ctx context.Context, id, workspace string, raw []byte, options storage.RehearsalOptions, store *storage.Store) Result {
	report, err := store.Rehearse(ctx, workspace, raw, options, s.localToolAvailability(), s.Lookup, s.projectToolVersion)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, report)
}
