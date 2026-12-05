package storage

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"

	"warigari/internal/domain"
)

type VaultMergePreview struct {
	Review    string            `json:"review"`
	Available bool              `json:"available"`
	Entries   []VaultMergeEntry `json:"entries,omitempty"`
}

type VaultMergeEntry struct {
	Name     string `json:"name"`
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	Conflict bool   `json:"conflict"`
}

func vaultBaseFile(revision string) string {
	return "credential-vault-base-" + revision + ".json"
}

func (state *localVault) acceptVaultBase(root *os.Root, document []byte) error {
	revision := vaultDigest(document)
	name := vaultBaseFile(revision)
	base, err := read(root, name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := atomic(root, name, document); err != nil {
			return err
		}
	case err != nil:
		return err
	case !bytes.Equal(base, document):
		return domain.Fail("IO_FAILED", "The saved encrypted baseline did not match its expected digest.")
	}
	previous := state.RemoteBase
	state.RemoteBase = revision
	if err := state.save(root); err != nil {
		return err
	}
	if previous != "" && previous != revision {
		name := vaultBaseFile(previous)
		if old, err := read(root, name); err == nil && vaultDigest(old) == previous {
			_ = root.Remove(name)
		}
	}
	return nil
}

func vaultReview(state *localVault, remote vaultRemote) string {
	return vaultDigest([]byte(strings.Join([]string{
		"warigari-vault-merge/v1", state.Scope, state.RemoteBase, vaultDigest(state.Document), vaultDigest(remote.document), remote.head,
	}, "\x00")))
}

func staleVaultReview() error {
	return domain.Fail("PLAN_STALE", "The local vault or the remote catalog changed. Review the vault again.")
}

func (s *Store) mergeVault(ctx context.Context, root *os.Root, c domain.Sync, state *localVault, request VaultRequest) (VaultStatus, error) {
	remote, err := s.observeVault(ctx, c, false)
	if err != nil {
		return VaultStatus{}, err
	}
	if len(remote.document) == 0 {
		return VaultStatus{}, domain.Fail("VAULT_NOT_FOUND", "No encrypted vault was found. The local vault was preserved.")
	}
	review := vaultReview(state, remote)
	apply := request.Action == "merge"
	if apply && request.MergeReview != review {
		return VaultStatus{}, staleVaultReview()
	}
	preview := &VaultMergePreview{Review: review}
	result := state.status("merge-preview")
	result.Merge = preview
	key, err := state.key(ctx, request)
	if err != nil {
		return VaultStatus{}, err
	}
	defer clear(key)
	local, err := decodeVault(state.Scope, key, state.Document)
	if err != nil {
		return VaultStatus{}, err
	}
	defer local.clear()
	incoming, err := decodeVault(state.Scope, key, remote.document)
	if err != nil {
		return VaultStatus{}, err
	}
	defer incoming.clear()
	baseData, _ := read(root, vaultBaseFile(state.RemoteBase))
	if state.RemoteBase == "" || vaultDigest(baseData) != state.RemoteBase {
		return unavailableVaultMerge(result, apply)
	}
	base, err := decodeVault(state.Scope, key, baseData)
	if err != nil {
		return unavailableVaultMerge(result, apply)
	}
	defer base.clear()

	preview.Available = true
	preview.Entries = reviewVaultEntries(&base, &local, &incoming)
	if !apply {
		return result, nil
	}
	merged, err := resolveVaultEntries(&local, &incoming, preview.Entries, request.MergeChoices)
	if err != nil {
		return VaultStatus{}, err
	}
	defer merged.clear()

	document := state.Document
	switch {
	case sameVaultEntries(&merged, &incoming):
		document = remote.document
	case !sameVaultEntries(&merged, &local):
		document, err = encodeVault(state.Scope, key, merged)
		if err != nil {
			return VaultStatus{}, err
		}
	}
	if err := s.verifyVaultReview(ctx, c, state, review); err != nil {
		return VaultStatus{}, err
	}
	backup := ""
	if !bytes.Equal(state.Document, document) {
		backup, err = saveVaultBackup(root, state.Document)
		if err != nil {
			return VaultStatus{}, err
		}
	}
	state.Document = document
	if err := state.acceptVaultBase(root, remote.document); err != nil {
		return VaultStatus{}, err
	}
	result = state.entriesStatus("merged", &merged)
	result.EncryptedBackup = backup
	return result, nil
}

func (s *Store) verifyVaultReview(ctx context.Context, c domain.Sync, state *localVault, review string) error {
	current, err := s.observeVault(ctx, c, false)
	if err != nil {
		return err
	}
	if vaultReview(state, current) != review {
		return staleVaultReview()
	}
	return nil
}

func unavailableVaultMerge(result VaultStatus, apply bool) (VaultStatus, error) {
	if apply {
		return VaultStatus{}, domain.Fail("VAULT_CONFLICT", "The common encrypted vault version is unavailable. Keep an encrypted backup before accepting the remote vault.")
	}
	return result, nil
}

func reviewVaultEntries(base, local, remote *vaultSecrets) []VaultMergeEntry {
	names := make(map[string]struct{})
	for _, document := range []*vaultSecrets{base, local, remote} {
		for _, name := range document.names() {
			names[name] = struct{}{}
		}
	}
	var entries []VaultMergeEntry
	for _, name := range slices.Sorted(maps.Keys(names)) {
		original, own, incoming := base.entry(name), local.entry(name), remote.entry(name)
		left, right := vaultEntryChange(original, own), vaultEntryChange(original, incoming)
		if left == "unchanged" && right == "unchanged" {
			continue
		}
		entries = append(entries, VaultMergeEntry{
			Name: name, Local: left, Remote: right,
			Conflict: left != "unchanged" && right != "unchanged" && !bytes.Equal(own, incoming),
		})
	}
	return entries
}

func vaultEntryChange(base, entry []byte) string {
	switch {
	case bytes.Equal(base, entry):
		return "unchanged"
	case base == nil:
		return "added"
	case entry == nil:
		return "deleted"
	default:
		return "updated"
	}
}

func resolveVaultEntries(local, remote *vaultSecrets, entries []VaultMergeEntry, choices map[string]string) (vaultSecrets, error) {
	conflicts := 0
	for _, entry := range entries {
		if entry.Conflict {
			conflicts++
			if value := choices[entry.Name]; value != "local" && value != "remote" {
				return vaultSecrets{}, domain.Fail("USER_SELECTION_REQUIRED", "Choose the local or remote version of every conflicting vault entry.")
			}
		}
	}
	if len(choices) != conflicts {
		return vaultSecrets{}, domain.Fail("INVALID_ARGUMENT", "Supply choices only for the conflicting vault entries.")
	}

	var merged vaultSecrets
	for _, name := range local.names() {
		merged.set(name, bytes.Clone(local.entry(name)))
	}
	for _, entry := range entries {
		useRemote := entry.Local == "unchanged" || choices[entry.Name] == "remote"
		if useRemote {
			if incoming := remote.entry(entry.Name); incoming != nil {
				merged.set(entry.Name, bytes.Clone(incoming))
			} else {
				clear(merged.take(entry.Name))
			}
		}
	}
	return merged, nil
}

func sameVaultEntries(left, right *vaultSecrets) bool {
	names := left.names()
	if len(names) != len(right.names()) {
		return false
	}
	for _, name := range names {
		if !bytes.Equal(left.entry(name), right.entry(name)) {
			return false
		}
	}
	return true
}
