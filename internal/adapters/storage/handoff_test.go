package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func handoffFixture(t *testing.T) (*Store, string, string, string, string) {
	t.Helper()
	store, root, ws, id := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	bare := gitFixture(t, dir, "remote", "get-url", "origin")
	gitFixture(t, dir, "remote", "set-url", "origin", "https://github.com/fixture/project.git")
	if err := setPinnedFixtureCatalog(t, store, ws, false); err != nil {
		t.Fatal(err)
	}
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if slices.Contains(args, "ls-remote") {
			args[len(args)-1] = bare
		}
		return gitclient.Execute(ctx, tool, cwd, args...)
	}}
	return store, dir, ws, id, bare
}

func TestHandoffChecksLocalWorkAndPublication(t *testing.T) {
	store, dir, ws, id, bare := handoffFixture(t)
	check := func(state string, verified bool) {
		t.Helper()
		report, err := store.CheckHandoff(t.Context(), ws, nil, "")
		if err != nil || len(report.Projects) != 1 {
			t.Fatalf("handoff: %+v %v", report, err)
		}
		row := report.Projects[0]
		if row.RepositoryID != id || row.State != state || row.Verified != verified {
			t.Fatalf("want %s verified=%t, got %+v problem %+v", state, verified, row, row.Problem)
		}
		if err := store.Validator.CheckTyped("handoff", report, nil); err != nil {
			t.Fatal(err)
		}
	}
	check("ready", true)
	if err := os.WriteFile(filepath.Join(dir, "local.txt"), []byte("work"), 0600); err != nil {
		t.Fatal(err)
	}
	check("dirty", true)
	gitFixture(t, dir, "add", "local.txt")
	gitFixture(t, dir, "commit", "-m", "local")
	check("unpublished", false)
	other := t.TempDir()
	gitFixture(t, other, "clone", bare, "peer")
	peer := filepath.Join(other, "peer")
	gitFixture(t, peer, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "remote")
	gitFixture(t, peer, "push")
	gitFixture(t, dir, "fetch", bare, "main:refs/remotes/origin/main")
	check("diverged", false)
	gitFixture(t, dir, "branch", "--unset-upstream")
	check("unknown", false)
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if slices.Contains(args, "ls-remote") {
			return nil, domain.Fail("AUTH_REQUIRED", "fixture")
		}
		return gitclient.Execute(ctx, tool, cwd, args...)
	}}
	gitFixture(t, dir, "branch", "--set-upstream-to=origin/main")
	gitFixture(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD^")
	check("unknown", false)
}

func TestWorkspaceActivityReadsOnlyRecordedStatus(t *testing.T) {
	store, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	rows, err := store.ProjectActivity(ctx, ws)
	if err != nil || len(rows) != 1 || rows[0].ObservedAt != "" {
		t.Fatalf("initial activity %+v %v", rows, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GitStatus(ctx, ws, []string{id}, false, false); err != nil {
		t.Fatal(err)
	}
	store.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Fatal("dashboard launched Git")
		return nil, nil
	}}
	rows, err = store.ProjectActivity(ctx, ws)
	if err != nil || len(rows) != 1 || !rows[0].Dirty || rows[0].ObservedAt == "" || rows[0].Branch != "main" {
		t.Fatalf("cached activity %+v %v", rows, err)
	}
}
