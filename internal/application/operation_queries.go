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

func operationHistory(ctx context.Context, request Request, store *storage.Store) Result {
	value := func(key string) string {
		text, _ := request.Arguments[key].(string)
		return text
	}
	page, err := store.OperationHistory(ctx, storage.HistoryQuery{
		Cursor: value("cursor"), OperationID: value("operationId"), Search: value("search"),
		From: value("from"), Until: value("until"),
	})
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, page)
}
