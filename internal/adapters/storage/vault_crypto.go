package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"
	"warigari/internal/domain"
)

const (
	vaultVersion      = 1
	vaultNamedVersion = 2
	vaultKeySize      = 32
	vaultSecretLimit  = 2048
	vaultFileLimit    = 64 << 10
	vaultEntryLimit   = 64
	localVaultFile    = "credential-vault.json"
	remoteVaultFile   = "warigari-vault.json"
)

type vaultEnvelope struct {
	Version int    `json:"version"`
	Data    []byte `json:"ciphertext"`
}

type vaultSecrets struct {
	OpenAI     []byte            `json:"openai,omitempty"`
	Cloudflare []byte            `json:"cloudflare,omitempty"`
	Entries    map[string][]byte `json:"entries,omitempty"`
}

const (
	openAIVaultName     = "OPENAI_API_KEY"
	cloudflareVaultName = "CLOUDFLARE_API_TOKEN"
)

var vaultEntryNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

func vaultEntryName(name string) string {
	switch name {
	case "openai":
		return openAIVaultName
	case "cloudflare":
		return cloudflareVaultName
	}
	return name
}

func builtinVaultEntry(name string) bool {
	return name == openAIVaultName || name == cloudflareVaultName
}

func (s *vaultSecrets) entry(name string) []byte {
	switch name {
	case openAIVaultName:
		return s.OpenAI
	case cloudflareVaultName:
		return s.Cloudflare
	default:
		return s.Entries[name]
	}
}

func (s *vaultSecrets) take(name string) []byte {
	value := s.entry(name)
	switch name {
	case openAIVaultName:
		s.OpenAI = nil
	case cloudflareVaultName:
		s.Cloudflare = nil
	default:
		delete(s.Entries, name)
	}
	return value
}

func (s *vaultSecrets) set(name string, value []byte) {
	clear(s.take(name))
	switch name {
	case openAIVaultName:
		s.OpenAI = value
	case cloudflareVaultName:
		s.Cloudflare = value
	default:
		if s.Entries == nil {
			s.Entries = make(map[string][]byte)
		}
		s.Entries[name] = value
	}
}

func (s *vaultSecrets) names() []string {
	result := make([]string, 0, len(s.Entries)+2)
	for _, name := range []string{openAIVaultName, cloudflareVaultName} {
		if s.entry(name) != nil {
			result = append(result, name)
		}
	}
	for name := range s.Entries {
		result = append(result, name)
	}
	slices.Sort(result)
	return result
}

func (s *vaultSecrets) clear() {
	clear(s.OpenAI)
	clear(s.Cloudflare)
	for _, value := range s.Entries {
		clear(value)
	}
}

func validVaultSecret(name string, data []byte) bool {
	if len(data) == 0 || len(data) > vaultSecretLimit || !utf8.Valid(data) || bytes.ContainsAny(data, "\x00\r\n") {
		return false
	}
	if !builtinVaultEntry(name) {
		return true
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
	if len(secrets.names()) > vaultEntryLimit {
		return nil, domain.Fail("INVALID_ARGUMENT", "The vault supports up to 64 entries.")
	}
	version := vaultVersion
	if len(secrets.Entries) > 0 {
		version = vaultNamedVersion
	}
	plain, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	ciphertext := vaultAEAD(key).Seal(nil, nil, plain, vaultAAD(version, scope))
	document, err := json.Marshal(vaultEnvelope{Version: version, Data: ciphertext})
	if len(document) > vaultFileLimit {
		return nil, domain.Fail("INVALID_ARGUMENT", "The combined vault entries exceed the encrypted document size limit.")
	}
	return document, err
}

func vaultAAD(version int, scope string) []byte {
	return []byte("warigari-vault/v" + strconv.Itoa(version) + "\x00" + scope)
}

func decodeVault(scope string, key, data []byte) (vaultSecrets, error) {
	var envelope vaultEnvelope
	_, parseErr := domain.Parse(data)
	if len(data) > vaultFileLimit || parseErr != nil || !decodeVaultJSON(data, &envelope) ||
		(envelope.Version != vaultVersion && envelope.Version != vaultNamedVersion) || len(envelope.Data) < 28 {
		return vaultSecrets{}, domain.Fail("SCHEMA_INVALID", "The vault document is invalid or uses an unsupported version.")
	}
	plain, err := vaultAEAD(key).Open(nil, nil, envelope.Data, vaultAAD(envelope.Version, scope))
	if err != nil {
		return vaultSecrets{}, domain.Fail("VAULT_KEY_INVALID", "The recovery code did not authenticate this vault.")
	}
	defer clear(plain)
	var secrets vaultSecrets
	_, parseErr = domain.Parse(plain)
	if parseErr != nil || !decodeVaultJSON(plain, &secrets) || !secrets.valid(envelope.Version) {
		secrets.clear()
		return vaultSecrets{}, domain.Fail("SCHEMA_INVALID", "The authenticated vault entries are invalid.")
	}
	return secrets, nil
}

func (s *vaultSecrets) valid(version int) bool {
	if (version == vaultVersion && s.Entries != nil) || len(s.names()) > vaultEntryLimit {
		return false
	}
	for name := range s.Entries {
		if builtinVaultEntry(name) || !vaultEntryNamePattern.MatchString(name) {
			return false
		}
	}
	for _, name := range s.names() {
		if !validVaultSecret(name, s.entry(name)) {
			return false
		}
	}
	return true
}
