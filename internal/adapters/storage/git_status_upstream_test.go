package storage

import (
	"context"
	"path/filepath"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestGitStatusDoesNotReuseFetchTimeForDifferentUpstream(t *testing.T) {
	ctx := context.Background()
	store, root, workspace, repo := gitWorkspace(t)
	project := filepath.Join(root, "project")
	backup := filepath.Join(t.TempDir(), "backup.git")
	gitFixture(t, root, "init", "--bare", "--initial-branch=main", backup)
	gitFixture(t, project, "remote", "add", "backup", backup)
	gitFixture(t, project, "push", "backup", "main")

	fetch := func() {
		t.Helper()
		plan, err := store.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{
			"repositoryIds": []string{repo},
		}), true)
		if err != nil {
			t.Fatal(err)
		}
		batch, err := store.GitApply(ctx, plan, domain.ID("req"), domain.Hash(plan.Plan.ID))
		if err != nil || batch.State != "succeeded" {
			t.Fatalf("fetch failed: state=%q items=%+v err=%v", batch.State, batch.Items, err)
		}
	}
	status := func() gitclient.Status {
		t.Helper()
		data, err := store.GitStatus(ctx, workspace, []string{repo}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return data["repositories"].([]gitclient.Status)[0]
	}

	fetch()
	original := status()
	if original.State != "fresh" || original.FetchedAt == nil || original.Remote != "origin" {
		t.Fatalf("expected fresh counts for origin: %+v", original)
	}

	gitFixture(t, project, "branch", "--set-upstream-to=backup/main")
	switched := status()
	if switched.State != "stale" || switched.FetchedAt != nil || switched.Remote != "backup" {
		t.Errorf("new upstream incorrectly reused the previous fetch: %+v", switched)
	}
	fetch()
	current := status()
	if current.State != "fresh" || current.FetchedAt == nil || current.Remote != "backup" {
		t.Fatalf("expected fresh counts after fetching the new upstream: %+v", current)
	}
}
