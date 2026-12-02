package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestGitHubSelectionPrivacyAndCreationReplay(t *testing.T) {
	s, _ := fixtureStore(t)
	ctx := context.Background()
	active := "developer"
	switches, creates := 0, 0
	s.Git = &gitclient.Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "auth status"):
			return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring","token":"SECRET_TOKEN"}]}}`), nil
		case strings.HasPrefix(joined, "auth switch"):
			switches++
			active = args[len(args)-1]
			return nil, nil
		case strings.HasPrefix(joined, "repo list"):
			return []byte(`[{"nameWithOwner":"developer/private-project","isPrivate":true,"viewerPermission":"ADMIN"}]`), nil
		case strings.HasPrefix(joined, "api --method POST"):
			creates++
			if !strings.Contains(joined, "private=true") {
				t.Fatal("creation not private")
			}
			return []byte(`{"full_name":"developer/private-project","private":true,"token":"SECRET_TOKEN"}`), nil
		}
		t.Fatal("unexpected command", tool, args)
		return nil, nil
	}}
	_, e := s.GitHub(ctx, "auth.select", map[string]any{"account": "developer"}, true)
	if e != nil || active != "developer" || switches != 0 {
		t.Fatalf("reusing the active account should not run gh auth switch: %v, %d switches", e, switches)
	}
	data, e := s.GitHub(ctx, "github.list", map[string]any{}, true)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), "SECRET_TOKEN") {
		t.Fatal("credential leaked")
	}
	args := map[string]any{"owner": "developer", "name": "private-project"}
	c := change("github.create", "", args)
	for i := 0; i < 2; i++ {
		data, e = s.GitHub(ctx, "github.create", args, true, c.RequestID, c.RequestDigest)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ = json.Marshal(data)
		if strings.Contains(string(raw), "SECRET_TOKEN") {
			t.Fatal("token leaked")
		}
	}
	if creates != 1 {
		t.Fatal("remote creation replayed")
	}
}

func TestGitHubCreateDoesNotRepeatAnUnconfirmedRemoteWriteAfterReopen(t *testing.T) {
	store, _ := fixtureStore(t)
	args := map[string]any{"owner": "developer", "name": "private-project"}
	request := change("github.create", "", args)
	posts := 0
	store.Git = &gitclient.Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "auth status --hostname github.com --json hosts":
			return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
		case "api --method POST user/repos -f name=private-project -F private=true":
			posts++
			// The request can leave this machine as soon as the transport is called.
			raw, err := os.ReadFile(filepath.Join(store.Directory, "github-writes", request.RequestID+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var intent githubWrite
			if err := json.Unmarshal(raw, &intent); err != nil {
				t.Fatal(err)
			}
			if intent.State != "pending" || intent.RequestID != request.RequestID || intent.Digest != request.RequestDigest || intent.Repository != nil {
				t.Fatal("missing pending intent for the outgoing create request")
			}
			return nil, domain.Fail("NETWORK_FAILED", "Creation response was lost.")
		default:
			t.Fatalf("unexpected %s call: %v", tool, args)
			return nil, nil
		}
	}}
	ctx := t.Context()
	if _, err := store.GitHub(ctx, "auth.select", map[string]any{"account": "developer"}, true); err != nil {
		t.Fatal(err)
	}
	_, err := store.GitHub(ctx, "github.create", args, true, request.RequestID, request.RequestDigest)
	requireCode(t, err, "NETWORK_FAILED")
	reopened, err := New(store.Directory, store.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = store.Git
	_, err = reopened.GitHub(ctx, "github.create", args, true, request.RequestID, request.RequestDigest)
	requireCode(t, err, "INTERRUPTED")
	different := change("github.create", "", map[string]any{"owner": "developer", "name": "another-project"})
	_, err = reopened.GitHub(ctx, "github.create", different.Arguments, true, request.RequestID, different.RequestDigest)
	requireCode(t, err, "REQUEST_ID_REUSED")
	if posts != 1 {
		t.Fatalf("expected one external creation attempt across restart, got %d", posts)
	}
}
