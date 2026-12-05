package application

import (
	"context"
	"warigari/internal/adapters/storage"
)

// CredentialVault is separate from the general request dispatcher so values never enter plans or receipts.
func (s *Service) CredentialVault(ctx context.Context, request storage.VaultRequest) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	status, err := store.CredentialVault(ctx, request)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, status)
}
