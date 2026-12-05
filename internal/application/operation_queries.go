package application

import (
	"context"

	"warigari/internal/adapters/storage"
)

func (s *Service) GitProgress(ctx context.Context, planID string) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	progress, err := store.GitProgress(ctx, planID)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, map[string]any{"progress": progress})
}

func (s *Service) HistoryPage(ctx context.Context, query storage.HistoryQuery) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	page, err := store.HistoryPage(ctx, query)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, page)
}
