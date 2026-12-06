package application

import (
	"context"
	"encoding/json"
	"warigari/internal/adapters/storage"
)

// ReviewPublication adds browser diagnostics without changing the strict CLI result.
func (s *Service) ReviewPublication(ctx context.Context, workspace string, destination storage.PublishDestination) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	p, err := store.Publish(ctx, workspace, storage.PublishRequest{PublishDestination: destination}, false)
	if err != nil {
		return failResult(id, err)
	}
	data := p.Result()
	if p.ReviewCounts != nil {
		data["reviewCounts"] = p.ReviewCounts
	}
	result := Success(id, data)
	result.Status = "planned"
	return result
}

func dispatchPublish(ctx context.Context, r Request, store *storage.Store) Result {
	var request storage.PublishRequest
	raw, err := json.Marshal(r.Arguments)
	if err != nil || json.Unmarshal(raw, &request) != nil {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "The publication arguments could not be read.")
	}
	p, err := store.Publish(ctx, r.WorkspaceID, request, r.Mode == "execute")
	data := p.Result()
	if err != nil {
		result := failResult(r.RequestID, err)
		if p.Stage != "" {
			result.Data = data
			result.Status = "partially-succeeded"
		}
		return result
	}
	result := Success(r.RequestID, data)
	if r.Mode != "execute" {
		result.Status = "planned"
	}
	return result
}
