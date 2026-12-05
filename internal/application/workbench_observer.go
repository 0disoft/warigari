package application

import (
	"context"

	"warigari/internal/adapters/storage"
)

func (s *Service) ObserveWorkbench(ctx context.Context) (*storage.WorkbenchRevisions, error) {
	store, err := s.stateStore()
	if err != nil {
		return nil, err
	}
	revisions, err := store.ObserveWorkbench(ctx)
	if err != nil {
		return nil, err
	}
	return &revisions, nil
}
