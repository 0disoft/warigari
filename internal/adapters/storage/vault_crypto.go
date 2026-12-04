package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"warigari/internal/domain"
)

const (
	vaultVersion     = 1
	vaultKeySize     = 32
	vaultSecretLimit = 2048
	vaultFileLimit   = 16 << 10
	localVaultFile   = "credential-vault.json"
	remoteVaultFile  = "warigari-vault.json"
)

type vaultEnvelope struct {
	Version int    `json:"version"`
	Data    []byte `json:"ciphertext"`
}

type vaultSecrets struct {
	OpenAI     []byte `json:"openai,omitempty"`
	Cloudflare []byte `json:"cloudflare,omitempty"`
}

func (s *vaultSecrets) value(provider string) (*[]byte, string) {
	switch provider {
	case "openai":
		return &s.OpenAI, "OPENAI_API_KEY"
	case "cloudflare":
		return &s.Cloudflare, "CLOUDFLARE_API_TOKEN"
	default:
		return nil, ""
	}
}

func (s *vaultSecrets) clear() {
	clear(s.OpenAI)
	clear(s.Cloudflare)
}

func validVaultSecret(data []byte) bool {
	if len(data) == 0 || len(data) > vaultSecretLimit {
		return false
	}
	for _, b := range data {
		if b < '!' || b > '~' {
			return false
		}
	}
	return true
}

func NewVaultRecoveryCode() []byte {
	key := make([]byte, vaultKeySize)
	defer clear(key)
	_, _ = rand.Read(key)
	code := make([]byte, base64.RawURLEncoding.EncodedLen(len(key)))
	base64.RawURLEncoding.Encode(code, key)
	return code
}

func decodeVaultKey(code []byte) ([]byte, error) {
	if len(code) != base64.RawURLEncoding.EncodedLen(vaultKeySize) {
		return nil, invalidRecoveryCode()
	}
	key := make([]byte, vaultKeySize)
	n, err := base64.RawURLEncoding.Strict().Decode(key, code)
	if err != nil || n != vaultKeySize {
		clear(key)
		return nil, invalidRecoveryCode()
	}
	return key, nil
}

func invalidRecoveryCode() error {
	return domain.Fail("VAULT_KEY_INVALID", "Enter the vault's recovery code.")
}

func decodeVaultJSON(data []byte, target any) bool {
	if !json.Valid(data) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(new(any)) == io.EOF
}

func vaultAEAD(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic("invalid internal vault key length")
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic("AES must support GCM")
	}
	return aead
}

func encodeVault(scope string, key []byte, secrets vaultSecrets) ([]byte, error) {
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	ciphertext := vaultAEAD(key).Seal(nil, nil, plain, []byte("warigari-vault/v1\x00"+scope))
	return json.Marshal(vaultEnvelope{Version: vaultVersion, Data: ciphertext})
}

func decodeVault(scope string, key, data []byte) (vaultSecrets, error) {
	var envelope vaultEnvelope
	_, parseErr := domain.Parse(data)
	if len(data) > vaultFileLimit || parseErr != nil || !decodeVaultJSON(data, &envelope) || envelope.Version != vaultVersion || len(envelope.Data) < 28 {
		return vaultSecrets{}, domain.Fail("SCHEMA_INVALID", "The vault document is invalid or uses an unsupported version.")
	}
	plain, err := vaultAEAD(key).Open(nil, nil, envelope.Data, []byte("warigari-vault/v1\x00"+scope))
	if err != nil {
		return vaultSecrets{}, domain.Fail("VAULT_KEY_INVALID", "The recovery code did not authenticate this vault.")
	}
	defer clear(plain)
	var secrets vaultSecrets
	if !decodeVaultJSON(plain, &secrets) ||
		(secrets.OpenAI != nil && !validVaultSecret(secrets.OpenAI)) ||
		(secrets.Cloudflare != nil && !validVaultSecret(secrets.Cloudflare)) {
		secrets.clear()
		return vaultSecrets{}, domain.Fail("SCHEMA_INVALID", "The authenticated vault entries are invalid.")
	}
	return secrets, nil
}
