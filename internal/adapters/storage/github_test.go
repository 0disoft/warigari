package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"warigari/internal/adapters/gitclient"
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
