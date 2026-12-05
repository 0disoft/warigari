package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"warigari/internal/domain"
)

func TestVaultReviewedMergePreservesIndependentChangesAndRequiresConflictChoices(t *testing.T) {
	fixture := syncRemotes(t)
	a, _ := syncDevice(t, fixture)
	b, _ := syncDevice(t, fixture)
	connectSync(t, a)
	connectSync(t, b)
	remote := &testVaultRemote{head: strings.Repeat("a", 40)}
	remote.use(t, a)
	remote.use(t, b)
	code := NewVaultRecoveryCode()
	defer clear(code)
	recovery := func() ([]byte, error) { return bytes.Clone(code), nil }
	call := func(store *Store, req VaultRequest, want string) VaultStatus {
		t.Helper()
		if req.RecoveryCode == nil {
			req.RecoveryCode = recovery
		}
		status, err := store.CredentialVault(t.Context(), req)
		if want == "" {
			if err != nil {
				t.Fatalf("%s: %v", req.Action, err)
			}
		} else {
			var fault *domain.Fault
			if !errors.As(err, &fault) || fault.Code != want {
				t.Fatalf("%s: got %v, want %s", req.Action, err, want)
			}
		}
		return status
	}
	set := func(store *Store, name, value string) {
		t.Helper()
		call(store, VaultRequest{Action: "import", Provider: name, Import: func(string) ([]byte, error) {
			return []byte(value), nil
		}}, "")
	}

	call(a, VaultRequest{Action: "init", NewCode: recovery}, "")
	for _, name := range []string{"BOTH_TOKEN", "REMOVE_TOKEN", "SHARED_TOKEN"} {
		set(a, name, "fixture-initial")
	}
	initial := call(a, VaultRequest{Action: "upload"}, "")
	call(b, VaultRequest{Action: "download"}, "")
	set(a, "BOTH_TOKEN", "fixture-incoming")
	set(a, "REMOVE_TOKEN", "fixture-updated")
	set(a, "REMOTE_TOKEN", "fixture-remote-new")
	set(a, "SHARED_TOKEN", "fixture-same-update")
	call(a, VaultRequest{Action: "upload"}, "")

	set(b, "BOTH_TOKEN", "fixture-own")
	call(b, VaultRequest{Action: "remove", Provider: "REMOVE_TOKEN"}, "")
	set(b, "LOCAL_TOKEN", "fixture-local-new")
	set(b, "SHARED_TOKEN", "fixture-same-update")
	unchanged := call(b, VaultRequest{Action: "status"}, "")
	getReview := func() *VaultMergePreview {
		t.Helper()
		preview := call(b, VaultRequest{Action: "merge-preview"}, "").Merge
		if preview == nil || !preview.Available || preview.Review == "" {
			t.Fatal("common encrypted baseline was not recognized")
		}
		want := []VaultMergeEntry{
			{Name: "BOTH_TOKEN", Local: "updated", Remote: "updated", Conflict: true},
			{Name: "LOCAL_TOKEN", Local: "added", Remote: "unchanged"},
			{Name: "REMOTE_TOKEN", Local: "unchanged", Remote: "added"},
			{Name: "REMOVE_TOKEN", Local: "deleted", Remote: "updated", Conflict: true},
			{Name: "SHARED_TOKEN", Local: "updated", Remote: "updated"},
		}
		if !reflect.DeepEqual(preview.Entries, want) {
			t.Fatalf("unexpected preview: %+v", preview.Entries)
		}
		raw, err := json.Marshal(preview)
		if err != nil || bytes.Contains(raw, []byte("fixture-")) || bytes.Contains(raw, code) {
			t.Fatal("merge preview included credential material")
		}
		return preview
	}
	plan := getReview()
	merge := VaultRequest{Action: "merge", MergeReview: plan.Review}
	call(b, merge, "USER_SELECTION_REQUIRED")
	merge.MergeChoices = map[string]string{"BOTH_TOKEN": "remote", "REMOVE_TOKEN": "local", "LOCAL_TOKEN": "local"}
	call(b, merge, "INVALID_ARGUMENT")
	delete(merge.MergeChoices, "LOCAL_TOKEN")

	// Even a catalog-only commit invalidates a review. Change HEAD while the recovery code is requested.
	merge.RecoveryCode = func() ([]byte, error) {
		remote.head = strings.Repeat("b", 40)
		return recovery()
	}
	call(b, merge, "PLAN_STALE")
	if now := call(b, VaultRequest{Action: "status"}, ""); now.Revision != unchanged.Revision || remote.writes != 2 {
		t.Fatal("the stale review changed the local or remote vault")
	}
	merge.RecoveryCode = nil
	merge.MergeReview = getReview().Review
	merged := call(b, merge, "")
	if merged.Outcome != "merged" || !merged.LocalChanges || merged.EncryptedBackup == "" || remote.writes != 2 {
		t.Fatal("merge did not preserve an encrypted backup or performed an implicit remote write")
	}
	if _, err := os.Stat(filepath.Join(b.Directory, vaultBaseFile(initial.RemoteRevision))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("superseded encrypted baseline was not discarded: %v", err)
	}
	call(b, VaultRequest{Action: "upload", ExpectedRevision: merged.Revision}, "")
	downloaded := call(a, VaultRequest{Action: "download"}, "")
	key, err := decodeVaultKey(code)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	secrets, err := decodeVault(downloaded.Scope, key, remote.document)
	if err != nil {
		t.Fatal(err)
	}
	defer secrets.clear()
	for name, expected := range map[string]string{
		"BOTH_TOKEN": "fixture-incoming", "REMOVE_TOKEN": "", "LOCAL_TOKEN": "fixture-local-new",
		"REMOTE_TOKEN": "fixture-remote-new", "SHARED_TOKEN": "fixture-same-update",
	} {
		if !bytes.Equal(secrets.entry(name), []byte(expected)) {
			t.Errorf("incorrect merged entry %s", name)
		}
	}
	if remote.writes != 3 {
		t.Fatal("confirmed upload did not publish exactly one merged document")
	}
}

func TestVaultMergeFallsBackWhenEncryptedBaselineCannotBeVerified(t *testing.T) {
	fixture := syncRemotes(t)
	a, _ := syncDevice(t, fixture)
	b, _ := syncDevice(t, fixture)
	connectSync(t, a)
	connectSync(t, b)
	remote := &testVaultRemote{head: strings.Repeat("a", 40)}
	remote.use(t, a)
	remote.use(t, b)
	code := NewVaultRecoveryCode()
	defer clear(code)
	recovery := func() ([]byte, error) { return bytes.Clone(code), nil }
	call := func(store *Store, action string, value string) VaultStatus {
		t.Helper()
		result, err := store.CredentialVault(t.Context(), VaultRequest{
			Action: action, Provider: "openai", NewCode: recovery, RecoveryCode: recovery,
			Import: func(string) ([]byte, error) { return []byte(value), nil },
		})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return result
	}
	call(a, "init", "")
	call(a, "upload", "")
	original := call(b, "download", "")
	call(a, "import", "fixture-incoming")
	call(a, "upload", "")
	call(b, "import", "fixture-own")
	baseline := filepath.Join(b.Directory, vaultBaseFile(original.RemoteRevision))
	for _, missing := range []bool{true, false} {
		if missing {
			if err := os.Remove(baseline); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(baseline, remote.document, 0600); err != nil {
			t.Fatal(err)
		}
		preview := call(b, "merge-preview", "").Merge
		if preview == nil || preview.Available || len(preview.Entries) != 0 {
			t.Fatal("review used a missing or mismatched encrypted baseline")
		}
	}
	preview := call(b, "merge-preview", "").Merge
	_, err := b.CredentialVault(t.Context(), VaultRequest{Action: "merge", MergeReview: preview.Review, RecoveryCode: recovery})
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "VAULT_CONFLICT" {
		t.Fatalf("merge accepted an unverifiable encrypted baseline: %v", err)
	}
	saved, err := b.CredentialVault(t.Context(), VaultRequest{
		Action: "download", KeepBackup: true, MergeReview: preview.Review, RecoveryCode: recovery,
	})
	if err != nil || saved.LocalChanges || saved.EncryptedBackup == "" || remote.writes != 2 {
		t.Fatalf("reviewed fallback did not retain an encrypted backup: %v", err)
	}
}
