package httpui

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestVaultHTTPManagesEntriesWithoutReturningValues(t *testing.T) {
	s := fixture(t)
	code := prepareHTTPVault(t, s)
	const endpoint = "/api/v1/vault"
	const fakeValue = "fixture-password with spaces"
	if response := request(s, "GET", endpoint, "", "", nil, ""); response.Code != http.StatusUnauthorized {
		t.Fatal("vault accepted an unauthenticated request")
	}
	cookie, csrf := login(t, s)
	if response := request(s, "POST", endpoint, `{"action":"list"}`, testOrigin, cookie, ""); response.Code != http.StatusForbidden {
		t.Fatal("vault accepted a request without a CSRF token")
	}
	call := func(body vaultBody, expectedCode int) storage.VaultStatus {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		response := request(s, "POST", endpoint, string(raw), testOrigin, cookie, csrf)
		if response.Code != expectedCode {
			t.Fatalf("%s: status %d, expected %d", body.Action, response.Code, expectedCode)
		}
		contents := response.Body.String()
		if strings.Contains(contents, fakeValue) || strings.Contains(contents, code) || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("a vault response exposed credential material or was cacheable")
		}
		var result struct{ Data storage.VaultStatus }
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Data
	}
	call(vaultBody{Action: "merge", Review: "review", RecoveryCode: code}, http.StatusBadRequest)
	call(vaultBody{Action: "download", KeepBackup: true, RecoveryCode: code}, http.StatusBadRequest)
	call(vaultBody{Action: "merge-preview", Choices: map[string]string{"SERVICE_TOKEN": "remote"}}, http.StatusBadRequest)
	call(vaultBody{Action: "merge-preview", RecoveryCode: code}, http.StatusNotFound)
	initial := call(vaultBody{Action: "list", RecoveryCode: code}, http.StatusOK)
	if initial.EntryNames == nil || len(*initial.EntryNames) != 0 || initial.Revision == "" {
		t.Fatal("unexpected empty vault response")
	}
	name, renamed, value := "SERVICE_PASSWORD", "NEW_PASSWORD", fakeValue
	added := call(vaultBody{Action: "add", Name: name, Value: &value, RecoveryCode: code, Revision: initial.Revision}, http.StatusOK)
	if added.EntryNames == nil || !slices.Equal(*added.EntryNames, []string{name}) {
		t.Fatal("registered entry is missing")
	}
	call(vaultBody{Action: "remove", Name: name, RecoveryCode: code, Revision: added.Revision}, http.StatusBadRequest)
	call(vaultBody{Action: "remove", Name: name, RecoveryCode: code, Revision: initial.Revision, Confirmed: true}, http.StatusConflict)
	edited := call(vaultBody{Action: "update", Name: name, NewName: renamed, RecoveryCode: code, Revision: added.Revision, Value: &value}, http.StatusOK)
	if edited.EntryNames == nil || !slices.Equal(*edited.EntryNames, []string{renamed}) {
		t.Fatal("renamed entry is missing")
	}
	removed := call(vaultBody{Action: "remove", Name: renamed, RecoveryCode: code, Revision: edited.Revision, Confirmed: true}, http.StatusOK)
	if removed.EntryNames == nil || len(*removed.EntryNames) != 0 {
		t.Fatal("confirmed deletion did not remove the entry")
	}
}

func prepareHTTPVault(t *testing.T, s *Server) string {
	t.Helper()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.New(t.TempDir(), validator)
	if err != nil {
		t.Fatal(err)
	}
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" {
			switch args[0] {
			case "auth":
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
			case "repo":
				return []byte(`{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"}`), nil
			case "api":
				return []byte(`{"data":{"repository":{"nameWithOwner":"developer/catalog","isPrivate":true,"ref":{"target":{"oid":"1234567890123456789012345678901234567890","tree":{"entries":[]}}}}}}`), nil
			}
			t.Fatal("unexpected GitHub command")
		}
		if slices.Contains(args, "ls-remote") {
			return nil, nil
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	if _, err := store.GitHub(t.Context(), "auth.select", map[string]any{"account": "developer"}, true); err != nil {
		t.Fatal(err)
	}
	plan, err := store.SyncPrepare(t.Context(), storage.Change{
		Command: "sync.connect", RequestID: domain.ID("req"), RequestDigest: domain.Hash("connect"),
		Arguments: map[string]any{"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	operation, err := store.SyncApply(t.Context(), plan, domain.ID("req"), domain.Hash("apply connection"))
	if err != nil || operation.State != "succeeded" {
		t.Fatalf("apply catalog connection: %v, %s", err, operation.State)
	}
	s.app.Store = store
	code := string(storage.NewVaultRecoveryCode())
	if result := s.app.CredentialVault(t.Context(), storage.VaultRequest{
		Action: "init", NewCode: func() ([]byte, error) { return []byte(code), nil },
	}); !result.OK {
		t.Fatal(result.Errors)
	}
	return code
}
