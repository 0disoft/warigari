//go:build !windows && !darwin && !linux

package storage

func newVaultKeyring(string, string) vaultKeyring { return nil }
