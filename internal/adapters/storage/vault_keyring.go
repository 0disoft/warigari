package storage

import (
	"context"

	"warigari/internal/domain"
)

// Windows returns a DPAPI blob. Other backends return a marker to an OS record.
type vaultKeyring interface {
	load(context.Context, []byte) ([]byte, error)
	remember(context.Context, []byte) ([]byte, error)
	forget(context.Context, []byte) error
}

func vaultKeyringUnavailable() error {
	return domain.Fail("FEATURE_UNAVAILABLE", "A supported OS credential store is unavailable. Use the recovery code.")
}
