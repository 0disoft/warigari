//go:build darwin || linux

package storage

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"warigari/internal/domain"
)

const vaultKeyringService = "com.0disoft.warigari.vault"

type osVaultKeyring struct {
	program string
	account string
}

func newVaultKeyring(profile, scope string) vaultKeyring {
	program := "/usr/bin/security"
	if runtime.GOOS == "linux" {
		if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
			return nil
		}
		var err error
		program, err = exec.LookPath("secret-tool")
		if err != nil {
			return nil
		}
	}
	return osVaultKeyring{program: program, account: vaultDigest([]byte(filepath.Clean(profile) + "\x00" + scope))}
}

func (k osVaultKeyring) marker() []byte {
	return []byte("warigari-" + runtime.GOOS + "-keyring-v1")
}

func (k osVaultKeyring) load(ctx context.Context, marker []byte) ([]byte, error) {
	if !bytes.Equal(marker, k.marker()) {
		return nil, vaultKeyringUnavailable()
	}
	args := []string{"lookup", "service", vaultKeyringService, "account", k.account}
	if runtime.GOOS == "darwin" {
		args = []string{"find-generic-password", "-s", vaultKeyringService, "-a", k.account, "-w"}
	}
	var output boundedVaultOutput
	defer clear(output.data[:])
	if err := k.run(ctx, nil, &output, args...); err != nil {
		return nil, err
	}
	return decodeVaultKey(bytes.TrimSpace(output.data[:output.length]))
}

func (k osVaultKeyring) remember(ctx context.Context, key []byte) ([]byte, error) {
	prefix := ""
	args := []string{"store", "--label=Warigari vault key", "service", vaultKeyringService, "account", k.account}
	if runtime.GOOS == "darwin" {
		// Interactive mode reads the password over stdin, keeping it out of argv.
		args = []string{"-i"}
		prefix = "add-generic-password -s " + vaultKeyringService + " -a " + k.account + " -U -w "
	}
	input := make([]byte, len(prefix)+base64.RawURLEncoding.EncodedLen(len(key))+1)
	defer clear(input)
	copy(input, prefix)
	base64.RawURLEncoding.Encode(input[len(prefix):len(input)-1], key)
	input[len(input)-1] = '\n'
	if runtime.GOOS == "linux" {
		input = input[:len(input)-1]
	}
	if err := k.run(ctx, input, io.Discard, args...); err != nil {
		return nil, err
	}
	marker := k.marker()
	saved, err := k.load(ctx, marker)
	defer clear(saved)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(saved, key) != 1 {
		return nil, vaultOSKeyUnavailable()
	}
	return marker, nil
}

func (k osVaultKeyring) forget(ctx context.Context, marker []byte) error {
	if !bytes.Equal(marker, k.marker()) {
		return vaultKeyringUnavailable()
	}
	args := []string{"clear", "service", vaultKeyringService, "account", k.account}
	if runtime.GOOS == "darwin" {
		args = []string{"delete-generic-password", "-s", vaultKeyringService, "-a", k.account}
	}
	return k.run(ctx, nil, io.Discard, args...)
}

func (k osVaultKeyring) run(ctx context.Context, input []byte, output io.Writer, args ...string) error {
	limited, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limited, k.program, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Stdout = output
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return vaultOSKeyUnavailable()
	}
	return nil
}

func vaultOSKeyUnavailable() error {
	return domain.Fail("VAULT_LOCKED", "The OS credential store did not confirm the vault key operation. Check the store or use the recovery code.")
}

type boundedVaultOutput struct {
	data   [128]byte
	length int
}

func (w *boundedVaultOutput) Write(data []byte) (int, error) {
	w.length += copy(w.data[w.length:], data)
	return len(data), nil
}
