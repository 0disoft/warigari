package storage

import (
	"bytes"
	"context"
	"unsafe"
	"warigari/internal/domain"

	"golang.org/x/sys/windows"
)

type windowsVaultKeyring struct{ scope string }

func newVaultKeyring(_, scope string) vaultKeyring { return windowsVaultKeyring{scope} }

func (v windowsVaultKeyring) load(_ context.Context, blob []byte) ([]byte, error) {
	return deviceVaultKey(v.scope, blob, false)
}

func (v windowsVaultKeyring) remember(_ context.Context, key []byte) ([]byte, error) {
	return deviceVaultKey(v.scope, key, true)
}

func (windowsVaultKeyring) forget(context.Context, []byte) error { return nil }

func deviceVaultKey(scope string, data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, invalidRecoveryCode()
	}
	entropy := []byte("warigari-vault/device/v1\x00" + scope)
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	extra := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var output windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	if err != nil || output.Data == nil {
		return nil, domain.Fail("VAULT_LOCKED", "Windows could not access the remembered vault key. Use the recovery code.")
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	raw := unsafe.Slice(output.Data, output.Size)
	defer clear(raw)
	if !protect && len(raw) != vaultKeySize {
		return nil, invalidRecoveryCode()
	}
	return bytes.Clone(raw), nil
}
