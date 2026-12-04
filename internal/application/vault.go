package application

import (
	"context"
	"warigari/internal/adapters/storage"
)

// CredentialVault is deliberately absent from HTTP and the JSON request dispatcher.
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
