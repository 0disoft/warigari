package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"warigari/internal/domain"
)

// VaultRequest is a local CLI operation. Secret callbacks are never serialized.
type VaultRequest struct {
	Action       string
	Provider     string
	RecoveryCode func() ([]byte, error)
	NewCode      func() ([]byte, error)
	Import       func(environment string) ([]byte, error)
	Run          func(environment string, secret []byte) error
	KeepBackup   bool
	BackupName   string
}

var vaultBackupName = regexp.MustCompile(`^credential-vault-backup-op_[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\.json$`)

type VaultStatus struct {
	Scope           string `json:"scope"`
	Initialized     bool   `json:"initialized"`
	LocalChanges    bool   `json:"localChanges"`
	Remembered      bool   `json:"remembered"`
	CanRemember     bool   `json:"canRemember"`
	RemoteRevision  string `json:"remoteRevision,omitempty"`
	Outcome         string `json:"outcome"`
	EncryptedBackup string `json:"encryptedBackup,omitempty"`
}

type localVault struct {
	Version    int    `json:"version"`
	Scope      string `json:"scope"`
	RemoteBase string `json:"remoteBase,omitempty"`
	Document   []byte `json:"document"`
	DeviceKey  []byte `json:"deviceKey,omitempty"`
}

func vaultDigest(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (v localVault) status(outcome string) VaultStatus {
	return VaultStatus{
		Scope: v.Scope, Initialized: len(v.Document) != 0,
		LocalChanges: vaultDigest(v.Document) != v.RemoteBase,
		Remembered:   len(v.DeviceKey) != 0, CanRemember: canRememberVaultKey,
		RemoteRevision: v.RemoteBase, Outcome: outcome,
	}
}

func loadVault(root *os.Root, scope string) (localVault, error) {
	initial := localVault{Version: vaultVersion, Scope: scope}
	if root == nil {
		return initial, nil
	}
	raw, err := read(root, localVaultFile)
	if errors.Is(err, os.ErrNotExist) {
		return initial, nil
	}
	if err != nil {
		return localVault{}, err
	}
	var state localVault
	_, parseErr := domain.Parse(raw)
	baseValid := func(base string) bool {
		_, err := hex.DecodeString(base)
		return base == "" || len(base) == sha256.Size*2 && err == nil
	}
	if len(raw) > 2*vaultFileLimit || parseErr != nil || !decodeVaultJSON(raw, &state) || state.Version != vaultVersion ||
		state.Scope == "" || len(state.Document) == 0 || len(state.Document) > vaultFileLimit ||
		len(state.DeviceKey) > 4096 || !baseValid(state.RemoteBase) {
		return localVault{}, domain.Fail("SCHEMA_INVALID", "Local vault state is invalid or uses an unsupported version.")
	}
	if state.Scope != scope {
		return localVault{}, domain.Fail("VAULT_SCOPE_CHANGED", "Reconnect the catalog repository and branch associated with the local vault.")
	}
	return state, nil
}

func (v localVault) save(root *os.Root) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomic(root, localVaultFile, data)
}

func (v localVault) key(request VaultRequest) ([]byte, error) {
	if len(v.DeviceKey) != 0 && request.Action != "unlock" {
		if key, err := deviceVaultKey(v.Scope, v.DeviceKey, false); err == nil {
			return key, nil
		}
	}
	if request.RecoveryCode == nil {
		return nil, domain.Fail("VAULT_LOCKED", "Open a terminal and enter the recovery code.")
	}
	code, err := request.RecoveryCode()
	if err != nil {
		return nil, err
	}
	defer clear(code)
	return decodeVaultKey(code)
}

func (s *Store) CredentialVault(ctx context.Context, request VaultRequest) (VaultStatus, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return VaultStatus{}, err
	}
	c := view.Snapshot.Local.Sync
	if c == nil {
		return VaultStatus{}, domain.Fail("USER_SELECTION_REQUIRED", "Connect a private GitHub catalog before using its vault.")
	}
	scope := strings.ToLower(c.Repository.Host+"/"+c.Repository.Owner+"/"+c.Repository.Name) + "#" + c.Branch
	var result VaultStatus
	var selected []byte
	var environment string
	defer func() { clear(selected) }()
	err = s.withStoreLock(ctx, request.Action != "status" && request.Action != "run", ".vault-lock", func(root *os.Root) error {
		state, err := loadVault(root, scope)
		if err != nil {
			return err
		}
		result, selected, environment, err = s.applyVaultRequest(ctx, root, *c, state, request)
		return err
	})
	if err == nil && request.Action == "run" {
		err = request.Run(environment, selected)
	}
	return result, err
}

func (s *Store) applyVaultRequest(ctx context.Context, root *os.Root, c domain.Sync, state localVault, request VaultRequest) (VaultStatus, []byte, string, error) {
	result, err := s.changeVault(ctx, root, c, &state, request)
	if request.Action != "run" || err != nil {
		return result, nil, "", err
	}
	// Take the secret out of the vault lock before launching the child process.
	key, err := state.key(request)
	if err != nil {
		return result, nil, "", err
	}
	defer clear(key)
	secrets, err := decodeVault(state.Scope, key, state.Document)
	if err != nil {
		return result, nil, "", err
	}
	value, environment := secrets.value(request.Provider)
	if value == nil || request.Run == nil || len(*value) == 0 {
		secrets.clear()
		return result, nil, "", domain.Fail("VAULT_ENTRY_MISSING", "The requested provider credential is missing.")
	}
	selected := *value
	*value = nil
	secrets.clear()
	return result, selected, environment, nil
}

func (s *Store) changeVault(ctx context.Context, root *os.Root, c domain.Sync, state *localVault, request VaultRequest) (VaultStatus, error) {
	if request.Action == "status" {
		return state.status("status"), nil
	}
	if request.Action == "init" {
		return s.initVault(ctx, root, c, state, request)
	}
	if len(state.Document) == 0 && request.Action != "download" {
		return VaultStatus{}, domain.Fail("VAULT_NOT_INITIALIZED", "Initialize a new vault or download the existing one first.")
	}
	switch request.Action {
	case "run":
		return state.status("ran"), nil
	case "lock":
		state.DeviceKey = nil
		return state.status("locked"), state.save(root)
	case "upload", "download":
		return s.syncVault(ctx, root, c, state, request)
	case "unlock":
		if !canRememberVaultKey {
			return VaultStatus{}, domain.Fail("FEATURE_UNAVAILABLE", "Remembering the vault key is available on Windows.")
		}
	case "import", "remove", "restore":
	default:
		return VaultStatus{}, domain.Fail("INVALID_ARGUMENT", "Unknown vault operation.")
	}

	key, err := state.key(request)
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(key)
	secrets, err := decodeVault(state.Scope, key, state.Document)
	if err != nil {
		return VaultStatus{}, err
	}
	defer secrets.clear()
	if request.Action == "unlock" {
		state.DeviceKey, err = deviceVaultKey(state.Scope, key, true)
		if err != nil {
			return VaultStatus{}, err
		}
		return state.status("remembered"), state.save(root)
	}
	value, environment := secrets.value(request.Provider)
	if value == nil || request.Action == "import" && request.Import == nil {
		return VaultStatus{}, domain.Fail("INVALID_ARGUMENT", "Select openai or cloudflare.")
	}
	if request.Action == "remove" && len(*value) == 0 {
		return state.status("unchanged"), nil
	}
	clear(*value)
	*value = nil
	if request.Action == "import" {
		*value, err = request.Import(environment)
		if err != nil {
			return VaultStatus{}, err
		}
		if !validVaultSecret(*value) {
			return VaultStatus{}, domain.Fail("INVALID_ARGUMENT", "Enter a single nonempty API key or token without spaces.")
		}
	}
	if request.Action == "restore" {
		if !vaultBackupName.MatchString(request.BackupName) {
			return VaultStatus{}, domain.Fail("INVALID_ARGUMENT", "Use the encrypted backup filename returned by vault download.")
		}
		backup, err := read(root, request.BackupName)
		if errors.Is(err, os.ErrNotExist) {
			return VaultStatus{}, domain.Fail("RESOURCE_NOT_FOUND", "The encrypted vault backup was not found.")
		}
		if err != nil {
			return VaultStatus{}, err
		}
		prior, err := decodeVault(state.Scope, key, backup)
		if err != nil {
			return VaultStatus{}, err
		}
		defer prior.clear()
		saved, _ := prior.value(request.Provider)
		if len(*saved) == 0 {
			return VaultStatus{}, domain.Fail("VAULT_ENTRY_MISSING", "The requested provider credential is missing from the backup.")
		}
		*value, *saved = *saved, nil
	}
	state.Document, err = encodeVault(state.Scope, key, secrets)
	if err != nil {
		return VaultStatus{}, err
	}
	return state.status("updated"), state.save(root)
}

func (s *Store) initVault(ctx context.Context, root *os.Root, c domain.Sync, state *localVault, request VaultRequest) (VaultStatus, error) {
	if len(state.Document) != 0 {
		return VaultStatus{}, domain.Fail("VAULT_EXISTS", "This device already has a vault. Its contents were preserved.")
	}
	remote, err := s.observeVault(ctx, c, false)
	if err != nil {
		return VaultStatus{}, err
	}
	if len(remote.document) != 0 {
		return VaultStatus{}, domain.Fail("VAULT_EXISTS", "This catalog already has an encrypted vault. Download it first.")
	}
	if request.NewCode == nil {
		return VaultStatus{}, domain.Fail("USER_SELECTION_REQUIRED", "Initialize the vault from an interactive terminal.")
	}
	code, err := request.NewCode()
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(code)
	key, err := decodeVaultKey(code)
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(key)
	state.Document, err = encodeVault(state.Scope, key, vaultSecrets{})
	if err != nil {
		return VaultStatus{}, err
	}
	return state.status("initialized"), state.save(root)
}
