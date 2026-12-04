//go:build !windows

package storage

import "warigari/internal/domain"

const canRememberVaultKey = false

func deviceVaultKey(string, []byte, bool) ([]byte, error) {
	return nil, domain.Fail("VAULT_LOCKED", "Remembering the vault key is available on Windows. Use the recovery code.")
}
