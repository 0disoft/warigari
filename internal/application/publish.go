package application

import (
	"context"
	"encoding/json"
	"warigari/internal/adapters/storage"
)

// ReviewPublication adds browser diagnostics without changing the strict CLI result.
func (s *Service) ReviewPublication(ctx context.Context, workspace, relative, owner, name string) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	p, err := store.Publish(ctx, workspace, relative, owner, name, nil, "", false)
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
	arg := func(key string) string { value, _ := r.Arguments[key].(string); return value }
	var files []string
	raw, _ := json.Marshal(r.Arguments["files"])
	_ = json.Unmarshal(raw, &files)
	p, err := store.Publish(ctx, r.WorkspaceID, arg("relativePath"), arg("owner"), arg("name"), files, arg("review"), r.Mode == "execute")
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
