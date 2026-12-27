package application

import (
	"context"

	"warigari/internal/adapters/storage"
)

func (s *Service) CheckHistory(ctx context.Context, id string) Result {
	history, err := s.ReadCheckHistory(ctx)
	if err != nil {
		return failResult(id, err)
	}
	for _, records := range [][]storage.CheckRecord{history.Catalog, history.Archive} {
		for i := range records {
			records[i] = records[i].Legacy()
		}
	}
	return Success(id, history)
}

func (s *Service) ReadCheckHistory(ctx context.Context) (storage.CheckHistory, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.CheckHistory{}, err
	}
	legacy, _ := s.UISessionCache()
	return store.CheckHistory(ctx, legacy)
}

func (s *Service) AppendCheck(ctx context.Context, kind string, check storage.CheckRecord) (storage.CheckHistory, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.CheckHistory{}, err
	}
	legacy, _ := s.UISessionCache()
	return store.AppendCheck(ctx, legacy, kind, check)
}
