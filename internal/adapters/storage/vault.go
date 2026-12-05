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

// VaultRequest is a local operation. Secret callbacks are never serialized.
type VaultRequest struct {
	Action           string
	Provider         string
	NewName          string
	ExpectedRevision string
	RecoveryCode     func() ([]byte, error)
	NewCode          func() ([]byte, error)
	Import           func(environment string) ([]byte, error)
	Run              func(environment string, secret []byte, entryNames []string) error
	KeepBackup       bool
	BackupName       string
	MergeReview      string
	MergeChoices     map[string]string
}

var vaultBackupName = regexp.MustCompile(`^credential-vault-backup-op_[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\.json$`)

type VaultStatus struct {
	Scope            string             `json:"scope"`
	Initialized      bool               `json:"initialized"`
	LocalChanges     bool               `json:"localChanges"`
	Remembered       bool               `json:"remembered"`
	CanRemember      bool               `json:"canRemember"`
	RemoteRevision   string             `json:"remoteRevision,omitempty"`
	Revision         string             `json:"revision,omitempty"`
	EntryNames       *[]string          `json:"entryNames,omitempty"`
	Outcome          string             `json:"outcome"`
	EncryptedBackup  string             `json:"encryptedBackup,omitempty"`
	Merge            *VaultMergePreview `json:"merge,omitempty"`
	NamedEntryFormat bool               `json:"-"`
}

type localVault struct {
	Version    int    `json:"version"`
	Scope      string `json:"scope"`
	RemoteBase string `json:"remoteBase,omitempty"`
	Document   []byte `json:"document"`
	DeviceKey  []byte `json:"deviceKey,omitempty"`
	keyring    vaultKeyring
}

func vaultDigest(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (v localVault) status(outcome string) VaultStatus {
	revision := vaultDigest(v.Document)
	var envelope struct{ Version int }
	_ = json.Unmarshal(v.Document, &envelope)
	return VaultStatus{
		Scope: v.Scope, Initialized: len(v.Document) != 0,
		LocalChanges: revision != v.RemoteBase,
		Remembered:   len(v.DeviceKey) != 0, CanRemember: v.keyring != nil,
		RemoteRevision: v.RemoteBase, Revision: revision, Outcome: outcome,
		NamedEntryFormat: envelope.Version == vaultNamedVersion,
	}
}

func (v localVault) entriesStatus(outcome string, secrets *vaultSecrets) VaultStatus {
	status := v.status(outcome)
	names := secrets.names()
	status.EntryNames = &names
	return status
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

func (v localVault) key(ctx context.Context, request VaultRequest) ([]byte, error) {
	if len(v.DeviceKey) != 0 && request.Action != "unlock" && v.keyring != nil {
		if key, err := v.keyring.load(ctx, v.DeviceKey); err == nil {
			return key, nil
		}
	}
	if request.RecoveryCode == nil {
		return nil, domain.Fail("VAULT_LOCKED", "Enter the recovery code or unlock the vault on this device.")
	}
	code, err := request.RecoveryCode()
	if err != nil {
		return nil, err
	}
	defer clear(code)
	return decodeVaultKey(code)
}

func vaultScope(c domain.Sync) string {
	return strings.ToLower(c.Repository.Host+"/"+c.Repository.Owner+"/"+c.Repository.Name) + "#" + c.Branch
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
	scope := vaultScope(*c)
	var result VaultStatus
	var selected []byte
	var environment string
	var entryNames []string
	defer func() { clear(selected) }()
	readOnly := request.Action == "status" || request.Action == "run" || request.Action == "list" || request.Action == "merge-preview"
	err = s.withStoreLock(ctx, !readOnly, ".vault-lock", func(root *os.Root) error {
		state, err := loadVault(root, scope)
		if err != nil {
			return err
		}
		state.keyring = newVaultKeyring(s.Directory, scope)
		result, selected, environment, entryNames, err = s.applyVaultRequest(ctx, root, *c, state, request)
		return err
	})
	if err == nil && request.Action == "run" {
		err = request.Run(environment, selected, entryNames)
	}
	return result, err
}

func (s *Store) applyVaultRequest(ctx context.Context, root *os.Root, c domain.Sync, state localVault, request VaultRequest) (VaultStatus, []byte, string, []string, error) {
	result, err := s.changeVault(ctx, root, c, &state, request)
	if request.Action != "run" || err != nil {
		return result, nil, "", nil, err
	}
	// Take the secret out of the vault lock before launching the child process.
	key, err := state.key(ctx, request)
	if err != nil {
		return result, nil, "", nil, err
	}
	defer clear(key)
	secrets, err := decodeVault(state.Scope, key, state.Document)
	if err != nil {
		return result, nil, "", nil, err
	}
	defer secrets.clear()
	name := vaultEntryName(request.Provider)
	if request.Run == nil || secrets.entry(name) == nil {
		return result, nil, "", nil, domain.Fail("VAULT_ENTRY_MISSING", "The requested credential is missing.")
	}
	names := secrets.names()
	return result, secrets.take(name), name, names, nil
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
		if len(state.DeviceKey) != 0 {
			if state.keyring == nil {
				return VaultStatus{}, vaultKeyringUnavailable()
			}
			if err := state.keyring.forget(ctx, state.DeviceKey); err != nil {
				return VaultStatus{}, err
			}
		}
		state.DeviceKey = nil
		return state.status("locked"), state.save(root)
	case "merge-preview", "merge":
		return s.mergeVault(ctx, root, c, state, request)
	case "upload", "download":
		return s.syncVault(ctx, root, c, state, request)
	case "unlock":
		if state.keyring == nil {
			return VaultStatus{}, vaultKeyringUnavailable()
		}
	case "list", "add", "update", "import", "remove", "restore":
	default:
		return VaultStatus{}, domain.Fail("INVALID_ARGUMENT", "Unknown vault operation.")
	}
	if request.ExpectedRevision != "" && request.ExpectedRevision != vaultDigest(state.Document) {
		return VaultStatus{}, domain.Fail("PLAN_STALE", "The vault changed. Refresh the entries before saving.")
	}

	key, err := state.key(ctx, request)
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(key)
	secrets, err := decodeVault(state.Scope, key, state.Document)
	if err != nil {
		return VaultStatus{}, err
	}
	defer secrets.clear()
	if request.Action == "list" {
		return state.entriesStatus("listed", &secrets), nil
	}
	if request.Action == "unlock" {
		hadKey := len(state.DeviceKey) != 0
		state.DeviceKey, err = state.keyring.remember(ctx, key)
		if err != nil {
			return VaultStatus{}, err
		}
		if err := state.save(root); err != nil {
			if !hadKey {
				return VaultStatus{}, errors.Join(err, state.keyring.forget(context.WithoutCancel(ctx), state.DeviceKey))
			}
			return VaultStatus{}, err
		}
		return state.entriesStatus("remembered", &secrets), nil
	}
	changed, err := changeVaultEntry(root, state.Scope, key, &secrets, request)
	if err != nil {
		return VaultStatus{}, err
	}
	if !changed {
		return state.entriesStatus("unchanged", &secrets), nil
	}
	state.Document, err = encodeVault(state.Scope, key, secrets)
	if err != nil {
		return VaultStatus{}, err
	}
	return state.entriesStatus("updated", &secrets), state.save(root)
}

func changeVaultEntry(root *os.Root, scope string, key []byte, secrets *vaultSecrets, request VaultRequest) (bool, error) {
	name := vaultEntryName(request.Provider)
	target := name
	if request.NewName != "" && request.Action == "update" {
		target = vaultEntryName(request.NewName)
	}
	if !vaultEntryNamePattern.MatchString(name) || !vaultEntryNamePattern.MatchString(target) {
		return false, domain.Fail("INVALID_ARGUMENT", "Use a name of up to 64 uppercase letters, digits, and underscores, starting with a letter or underscore.")
	}
	existing := secrets.entry(name)
	switch request.Action {
	case "remove":
		clear(secrets.take(name))
		return existing != nil, nil
	case "restore":
		value, err := restoreVaultEntry(root, scope, key, request.BackupName, name)
		if err != nil {
			return false, err
		}
		secrets.set(name, value)
		return true, nil
	case "add":
		if existing != nil {
			return false, domain.Fail("VAULT_EXISTS", "An entry with that name already exists.")
		}
	case "update":
		if existing == nil {
			return false, domain.Fail("VAULT_ENTRY_MISSING", "The requested vault entry is missing.")
		}
		if target != name && secrets.entry(target) != nil {
			return false, domain.Fail("VAULT_EXISTS", "An entry with the new name already exists.")
		}
		if request.Import == nil && target == name {
			return false, nil
		}
	}
	if (request.Action == "add" || request.Action == "import") && request.Import == nil {
		return false, domain.Fail("INVALID_ARGUMENT", "Provide a value for this vault entry.")
	}
	value := existing
	if request.Import != nil {
		var err error
		value, err = request.Import(target)
		if err != nil {
			clear(value)
			return false, err
		}
	}
	if !validVaultSecret(target, value) {
		if request.Import != nil {
			clear(value)
		}
		return false, domain.Fail("INVALID_ARGUMENT", "Enter a nonempty single-line credential of up to 2048 bytes. Built-in provider keys cannot contain spaces or non-ASCII characters.")
	}
	previous := secrets.take(name)
	if request.Import != nil {
		clear(previous)
	}
	secrets.set(target, value)
	return true, nil
}

func restoreVaultEntry(root *os.Root, scope string, key []byte, filename, name string) ([]byte, error) {
	if !vaultBackupName.MatchString(filename) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Use the encrypted backup filename returned by vault download.")
	}
	backup, err := read(root, filename)
	if errors.Is(err, os.ErrNotExist) {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "The encrypted vault backup was not found.")
	}
	if err != nil {
		return nil, err
	}
	prior, err := decodeVault(scope, key, backup)
	if err != nil {
		return nil, err
	}
	defer prior.clear()
	value := prior.take(name)
	if value == nil {
		return nil, domain.Fail("VAULT_ENTRY_MISSING", "The requested credential is missing from the backup.")
	}
	return value, nil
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
