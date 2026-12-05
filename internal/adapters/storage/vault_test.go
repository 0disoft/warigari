package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"warigari/internal/domain"
)

func TestVaultTwoDevicesAndConcurrentChanges(t *testing.T) {
	ctx := context.Background()
	fixture := syncRemotes(t)
	a, aroot := syncDevice(t, fixture)
	b, _ := syncDevice(t, fixture)
	sourceCatalog(t, a, aroot, fixture)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)

	head := strings.TrimSpace(gitFixture(t, fixture.Catalog, "rev-parse", "refs/heads/main"))
	remote := &testVaultRemote{head: head}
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
		status, err := store.CredentialVault(ctx, req)
		if want == "" {
			if err != nil {
				t.Fatalf("%s: %v", req.Action, err)
			}
		} else {
			var fault *domain.Fault
			if !errors.As(err, &fault) || fault.Code != want {
				t.Fatalf("%s: expected %s, got %v", req.Action, want, err)
			}
		}
		return status
	}
	importKey := func(store *Store, provider, item string) {
		t.Helper()
		call(store, VaultRequest{Action: "import", Provider: provider, Import: func(string) ([]byte, error) {
			return []byte(item), nil
		}}, "")
	}
	checkItem := func(store *Store, provider, variable, item string) {
		t.Helper()
		called := false
		call(store, VaultRequest{Action: "run", Provider: provider, Run: func(name string, value []byte, _ []string) error {
			called = true
			if name != variable || !bytes.Equal(value, []byte(item)) {
				t.Fatal("incorrect child credential")
			}
			return nil
		}}, "")
		if !called {
			t.Fatal("child did not receive a credential")
		}
	}
	call(a, VaultRequest{Action: "init", NewCode: recovery}, "")
	importKey(a, "openai", "fixture-openai-one")
	importKey(a, "cloudflare", "fixture-cloudflare-one")
	view, err := a.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checks := a.credentialReadiness(ctx, view.Snapshot.Local.Sync, []string{"OPENAI_API_KEY"})
	if len(checks) != 1 || checks[0] != (CredentialReadiness{Name: "OPENAI_API_KEY", State: "locked"}) {
		t.Fatalf("locked readiness should report only the requested entry: %+v", checks)
	}
	legacy := call(a, VaultRequest{Action: "status"}, "")
	if legacy.NamedEntryFormat {
		t.Fatal("built-in credentials no longer use the legacy format")
	}
	call(a, VaultRequest{Action: "upload", ExpectedRevision: "previous-review"}, "PLAN_STALE")
	if remote.writes != 0 {
		t.Fatal("stale upload review reached the remote")
	}

	remote.lostReply = true
	call(a, VaultRequest{Action: "upload"}, "VAULT_UPLOAD_UNCONFIRMED")
	if status := call(a, VaultRequest{Action: "upload"}, ""); status.Outcome != "confirmed" || remote.writes != 1 {
		t.Fatal("retry did not reconcile the committed upload")
	}
	call(b, VaultRequest{Action: "init", NewCode: recovery}, "VAULT_EXISTS")
	wrong := func() ([]byte, error) { return NewVaultRecoveryCode(), nil }
	call(b, VaultRequest{Action: "download", RecoveryCode: wrong}, "VAULT_KEY_INVALID")
	if call(b, VaultRequest{Action: "status"}, "").Initialized {
		t.Fatal("a wrong recovery code initialized the second device")
	}
	call(b, VaultRequest{Action: "download"}, "")
	checkItem(b, "openai", "OPENAI_API_KEY", "fixture-openai-one")
	checkItem(b, "cloudflare", "CLOUDFLARE_API_TOKEN", "fixture-cloudflare-one")

	importKey(a, "openai", "fixture-openai-two")
	importKey(b, "openai", "fixture-openai-conflict")
	remote.moveHead = true
	call(a, VaultRequest{Action: "upload"}, "VAULT_UPLOAD_UNCONFIRMED")
	if remote.writes != 1 {
		t.Fatal("write with stale branch head reached the remote vault")
	}
	call(a, VaultRequest{Action: "upload"}, "")
	call(b, VaultRequest{Action: "upload"}, "VAULT_CONFLICT")
	call(b, VaultRequest{Action: "download"}, "VAULT_CONFLICT")
	checkItem(b, "openai", "OPENAI_API_KEY", "fixture-openai-conflict")
	updated := call(b, VaultRequest{Action: "download", KeepBackup: true}, "")
	backup, err := os.ReadFile(filepath.Join(b.Directory, updated.EncryptedBackup))
	if err != nil {
		t.Fatal(err)
	}
	key, err := decodeVaultKey(code)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	recovered, err := decodeVault(updated.Scope, key, backup)
	defer recovered.clear()
	if err != nil || string(recovered.OpenAI) != "fixture-openai-conflict" {
		t.Fatal("the conflict backup did not preserve local changes")
	}
	checkItem(b, "openai", "OPENAI_API_KEY", "fixture-openai-two")
	checkItem(b, "cloudflare", "CLOUDFLARE_API_TOKEN", "fixture-cloudflare-one")
	call(b, VaultRequest{Action: "restore", Provider: "openai", BackupName: updated.EncryptedBackup}, "")
	checkItem(b, "openai", "OPENAI_API_KEY", "fixture-openai-conflict")
	checkItem(b, "cloudflare", "CLOUDFLARE_API_TOKEN", "fixture-cloudflare-one")
	localStatus := call(b, VaultRequest{Action: "list"}, "")
	if localStatus.EntryNames == nil || !slices.Equal(*localStatus.EntryNames, []string{"CLOUDFLARE_API_TOKEN", "OPENAI_API_KEY"}) {
		t.Fatal("legacy credentials were not listed")
	}
	named := call(b, VaultRequest{Action: "add", Provider: "FIXTURE_ACCOUNT", ExpectedRevision: localStatus.Revision, Import: func(string) ([]byte, error) {
		return []byte("fixture-이름 with spaces"), nil
	}}, "")
	call(b, VaultRequest{Action: "remove", Provider: "FIXTURE_ACCOUNT", ExpectedRevision: localStatus.Revision}, "PLAN_STALE")
	call(b, VaultRequest{Action: "update", Provider: "FIXTURE_ACCOUNT", NewName: "OPENAI_API_KEY", ExpectedRevision: named.Revision}, "VAULT_EXISTS")
	call(b, VaultRequest{Action: "update", Provider: "FIXTURE_ACCOUNT", NewName: "FIXTURE_USERNAME", ExpectedRevision: named.Revision}, "")
	call(b, VaultRequest{Action: "upload"}, "")
	downloaded := call(a, VaultRequest{Action: "download"}, "")
	if downloaded.EntryNames == nil || !slices.Equal(*downloaded.EntryNames, []string{"CLOUDFLARE_API_TOKEN", "FIXTURE_USERNAME", "OPENAI_API_KEY"}) {
		t.Fatal("named credential did not sync alongside the legacy credentials")
	}
	checkItem(a, "FIXTURE_USERNAME", "FIXTURE_USERNAME", "fixture-이름 with spaces")
	decoded, err := decodeVault(downloaded.Scope, key, remote.document)
	defer decoded.clear()
	if err != nil || string(decoded.entry("FIXTURE_USERNAME")) != "fixture-이름 with spaces" {
		t.Fatal("the rename and sync did not preserve the credential value")
	}
	call(a, VaultRequest{Action: "update", Provider: "FIXTURE_USERNAME", Import: func(string) ([]byte, error) {
		return []byte("fixture-replacement"), nil
	}}, "")
	call(a, VaultRequest{Action: "remove", Provider: "FIXTURE_USERNAME"}, "")
	checkItem(a, "cloudflare", "CLOUDFLARE_API_TOKEN", "fixture-cloudflare-one")
	if runtime.GOOS == "windows" || os.Getenv("WARIGARI_TEST_SECRET_SERVICE") == "1" {
		t.Cleanup(func() {
			_, _ = a.CredentialVault(context.Background(), VaultRequest{Action: "lock"})
		})
		remembered := call(a, VaultRequest{Action: "unlock"}, "")
		if !remembered.Remembered || !remembered.CanRemember {
			t.Fatal("key storage did not report a remembered key")
		}
		raw, err := os.ReadFile(filepath.Join(a.Directory, localVaultFile))
		if err != nil || bytes.Contains(raw, code) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(key))) {
			t.Fatal("local state did not keep the remembered recovery key protected")
		}
		for _, automation := range []VaultRequest{
			{Action: "add", Provider: "FIXTURE_AUTOMATION", Import: func(string) ([]byte, error) { return []byte("fixture-credential"), nil }},
			{Action: "update", Provider: "FIXTURE_AUTOMATION", NewName: "FIXTURE_AUTOMATED"},
			{Action: "list"},
			{Action: "remove", Provider: "FIXTURE_AUTOMATED"},
		} {
			if _, err := a.CredentialVault(ctx, automation); err != nil {
				t.Fatalf("remembered key could not perform %s without a prompt: %v", automation.Action, err)
			}
		}
		call(a, VaultRequest{Action: "lock"}, "")
		if _, err := a.CredentialVault(ctx, VaultRequest{Action: "list"}); err == nil {
			t.Fatal("locked vault still allowed non-interactive access")
		}
	}

	local, err := os.ReadFile(filepath.Join(b.Directory, localVaultFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{local, remote.document, backup} {
		if bytes.Contains(data, []byte("fixture-")) || bytes.Contains(data, code) {
			t.Fatal("serialized vault contains plaintext credentials or recovery material")
		}
	}
	remote.isPublic = true
	call(a, VaultRequest{Action: "upload"}, "SYNC_NOT_PRIVATE")
	call(b, VaultRequest{Action: "download"}, "SYNC_NOT_PRIVATE")
}

func TestVaultCiphertextIsBoundToTheCatalogAndAuthenticated(t *testing.T) {
	code := NewVaultRecoveryCode()
	defer clear(code)
	key, err := decodeVaultKey(code)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	plain := vaultSecrets{OpenAI: []byte("test-only")}
	defer plain.clear()
	document, err := encodeVault("catalog#main", key, plain)
	if err != nil {
		t.Fatal(err)
	}
	second, err := encodeVault("catalog#main", key, plain)
	if err != nil || bytes.Equal(document, second) {
		t.Fatal("encryptions of the same data should use independent nonces")
	}
	if _, err := decodeVault("catalog#other", key, document); err == nil {
		t.Fatal("accepted ciphertext copied from another branch")
	}
	var envelope vaultEnvelope
	if err := json.Unmarshal(document, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope.Data[len(envelope.Data)-1] ^= 1
	tampered, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeVault("catalog#main", key, tampered); err == nil {
		t.Fatal("accepted tampered ciphertext")
	}
}

type testVaultRemote struct {
	head, blob          string
	document            []byte
	lostReply, moveHead bool
	isPublic            bool
	writes              int
}

func (f *testVaultRemote) use(t *testing.T, store *Store) {
	t.Helper()
	original := store.Git.Run
	store.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool != "gh" || len(args) != 6 || !slices.Equal(args[:5], []string{"api", "graphql", "--method", "POST", "--input"}) {
			return original(ctx, tool, dir, args...)
		}
		raw, err := os.ReadFile(args[5])
		if err != nil {
			return nil, err
		}
		var request struct {
			Query     string
			Variables struct {
				Owner, Repo, Ref, OID string
				Input                 struct {
					ExpectedHeadOid string
					Branch          map[string]string
					FileChanges     struct{ Additions []map[string]string }
				}
			}
		}
		if json.Unmarshal(raw, &request) != nil {
			t.Fatal("invalid mock GitHub request")
		}
		response := func(value any) ([]byte, error) {
			return json.Marshal(map[string]any{"data": value})
		}
		repository := map[string]any{"nameWithOwner": "developer/catalog", "isPrivate": !f.isPublic}
		switch request.Query {
		case vaultTreeQuery:
			if request.Variables.Ref != "refs/heads/main" {
				t.Fatal("unexpected remote ref")
			}
			entries := []map[string]any{}
			if f.document != nil {
				entries = append(entries, map[string]any{"name": remoteVaultFile, "mode": 0100644, "oid": f.blob})
			}
			repository["ref"] = map[string]any{"target": map[string]any{"oid": f.head, "tree": map[string]any{"entries": entries}}}
		case vaultBlobQuery:
			if request.Variables.OID != f.blob {
				t.Fatal("read must pin the observed blob")
			}
			repository["object"] = map[string]any{"oid": f.blob, "text": string(f.document), "byteSize": len(f.document), "isBinary": false}
		case vaultWriteMutation:
			if f.moveHead {
				f.moveHead = false
				f.head = strings.Repeat("b", 40)
			}
			input := request.Variables.Input
			if input.ExpectedHeadOid != f.head {
				return []byte(`{"errors":[{"message":"branch changed"}]}`), nil
			}
			additions := input.FileChanges.Additions
			if f.isPublic || input.Branch["branchName"] != "main" || input.Branch["repositoryNameWithOwner"] != "developer/catalog" ||
				len(additions) != 1 || additions[0]["path"] != remoteVaultFile {
				t.Fatal("write escaped private repository, branch or file")
			}
			f.document, err = base64.StdEncoding.DecodeString(additions[0]["contents"])
			if err != nil {
				t.Fatal(err)
			}
			f.writes++
			f.head = vaultDigest(append(bytes.Clone(f.document), 'h'))[:40]
			f.blob = vaultDigest(f.document)[:40]
			if f.lostReply {
				f.lostReply = false
				return nil, domain.Fail("NETWORK_FAILED", "The mock response was lost.")
			}
			return response(map[string]any{"createCommitOnBranch": map[string]any{"commit": map[string]any{"oid": f.head}}})
		default:
			t.Fatal("unexpected query")
		}
		if request.Variables.Owner != "developer" || request.Variables.Repo != "catalog" {
			t.Fatal("unexpected remote repository")
		}
		return response(map[string]any{"repository": repository})
	}
}
