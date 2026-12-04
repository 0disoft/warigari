package storage

import (
	"bytes"
	"testing"
)

func TestVaultKeyUsesWindowsDeviceProtection(t *testing.T) {
	key, err := decodeVaultKey(NewVaultRecoveryCode())
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	protected, err := deviceVaultKey("catalog#main", key, true)
	if err != nil || bytes.Contains(protected, key) {
		t.Fatal("Windows did not protect the recovery key")
	}
	if _, err := deviceVaultKey("catalog#different", protected, false); err == nil {
		t.Fatal("Windows opened the key in a different vault scope")
	}
	unlocked, err := deviceVaultKey("catalog#main", protected, false)
	defer clear(unlocked)
	if err != nil || !bytes.Equal(key, unlocked) {
		t.Fatal("Windows did not recover the remembered key")
	}
}
