package storage

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestRemoteAccessUsesOnlySelectedGitIdentitiesWithoutChangingState(t *testing.T) {
	store, _, workspaceID, localID := gitWorkspace(t)
	readable, auth, unreachable, unknown, unselected := domain.ID("repo"), domain.ID("repo"), domain.ID("repo"), domain.ID("repo"), domain.ID("repo")
	ctx := t.Context()
	err := store.locked(ctx, true, func(data *os.Root) error {
		view, err := store.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		workspace, local := target.Find(workspaceID)
		local.Bindings = []domain.Binding{}
		for name, id := range map[string]string{"readable": readable, "auth": auth, "unreachable": unreachable, "unknown": unknown, "unselected": unselected} {
			workspace.Repositories = append(workspace.Repositories, domain.Repository{ID: id, DirectoryName: name,
				GitHub: &domain.GitHub{Host: "github.com", Owner: "fixture", Name: name}})
		}
		return store.commit(data, view, target)
	})
	if err != nil {
		t.Fatal(err)
	}
	gitlab, unset := "fixture/nested/project", ""
	if _, err := store.GitLabProject(ctx, workspaceID, localID, &gitlab, &unset); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 5)
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool != "git" || dir != store.Directory || len(args) < 5 ||
			!slices.Equal(args[len(args)-5:len(args)-2], []string{"ls-remote", "--symref", "--"}) || args[len(args)-1] != "HEAD" {
			t.Errorf("expected read-only Git transport outside checkouts: %v", args)
			return nil, domain.Fail("GIT_FAILED", "Unexpected fixture invocation.")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("probe has no deadline")
		}
		remote := args[len(args)-2]
		calls <- remote
		switch remote {
		case "git@github.com:fixture/readable.git", "git@gitlab.com:fixture/nested/project.git":
			return []byte("refs deliberately excluded from API"), nil
		case "git@github.com:fixture/auth.git":
			return nil, domain.Fail("AUTH_REQUIRED", "fixture diagnostic never returned")
		case "git@github.com:fixture/unreachable.git":
			return nil, domain.Fail("NETWORK_FAILED", "fixture diagnostic never returned")
		case "git@github.com:fixture/unknown.git":
			return nil, domain.Fail("GIT_FAILED", "fixture diagnostic never returned")
		default:
			t.Errorf("unselected remote contacted: %s", remote)
			return nil, domain.Fail("GIT_FAILED", "Unexpected fixture remote.")
		}
	}}
	_, err = store.CheckRemoteAccess(ctx, workspaceID, "ssh", []string{readable, domain.ID("repo")})
	requireCode(t, err, "RESOURCE_NOT_FOUND")
	_, err = store.CheckRemoteAccess(ctx, workspaceID, "ssh", []string{readable, readable})
	requireCode(t, err, "INVALID_ARGUMENT")
	if len(calls) != 0 {
		t.Fatal("invalid selection made transport calls")
	}
	result, err := store.CheckRemoteAccess(ctx, workspaceID, "ssh", []string{readable, auth, unreachable, unknown, localID})
	if err != nil || len(result.Projects) != 5 || len(calls) != 5 || result.Transport != "ssh" {
		t.Fatalf("remote access = %+v: %v", result, err)
	}
	for i, expected := range []string{"readable", "authentication-required", "connection-failed", "unknown", "readable"} {
		project := result.Projects[i]
		if _, err := time.Parse(time.RFC3339Nano, project.ObservedAt); project.State != expected || err != nil {
			t.Fatalf("project %d = %+v, want %s with a timestamp", i, project, expected)
		}
	}
	after, err := store.Load(ctx)
	if err != nil || *before.Digest != *after.Digest {
		t.Fatalf("remote read changed the state snapshot: %v", err)
	}
}
