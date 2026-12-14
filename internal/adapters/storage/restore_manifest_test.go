package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestPinnedRestoreReusesExactHeadAndStagesAlternateAndMissingCheckouts(t *testing.T) {
	ctx := t.Context()
	s, root, workspace, repository := gitWorkspace(t)
	project := filepath.Join(root, "project")
	localRemote := gitFixture(t, project, "remote", "get-url", "origin")
	const canonical = "https://github.com/fixture/project.git"
	old := gitFixture(t, project, "rev-parse", "HEAD")
	gitFixture(t, project, "remote", "set-url", "origin", canonical)
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		clone := false
		for i, arg := range args {
			clone = clone || arg == "clone"
			if arg == canonical {
				args[i] = localRemote
			}
		}
		result, err := gitclient.Execute(ctx, tool, dir, args...)
		if err == nil && clone {
			_, err = gitclient.Execute(ctx, "git", dir, "remote", "set-url", "origin", canonical)
		}
		return result, err
	}}
	if err := setPinnedFixtureCatalog(t, s, workspace, false); err != nil {
		t.Fatal(err)
	}
	manifest, err := s.CaptureRestoreManifest(ctx, workspace, []string{repository})
	if err != nil || len(manifest.Entries) != 1 || manifest.Entries[0].Revision != old {
		t.Fatalf("capture = %+v: %v", manifest, err)
	}
	assertAction := func(want, next string) {
		t.Helper()
		rows, err := s.ReviewPinnedRestore(ctx, workspace, manifest)
		if err != nil || len(rows) != 1 || rows[0].Action != want {
			t.Fatalf("restore review = %+v: %v; want %s", rows, err, want)
		}
		guide, err := s.NextPinnedRestoreActions(ctx, workspace, manifest)
		if err != nil || len(guide.Actions) != 1 || guide.Actions[0].Kind != next {
			t.Fatalf("next actions = %+v: %v; want %s", guide.Actions, err, next)
		}
		if err := s.Validator.CheckTyped("workspace-restore-next", guide, nil); err != nil {
			t.Fatal(err)
		}
	}
	assertAction("reuse", "connected")
	gitFixture(t, project, "commit", "--allow-empty", "-m", "new default")
	gitFixture(t, project, "push", localRemote, "HEAD:main")
	newHead := gitFixture(t, project, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(project, "draft.txt"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	assertAction("revision-conflict", "review-placement")
	restore := func(revision, alternate string) GitBatch {
		t.Helper()
		args := map[string]any{"repositoryIds": []string{repository}, "checkoutRevision": revision, "expectedRemote": "github.com/fixture/project"}
		if alternate != "" {
			args["alternateName"] = alternate
		}
		plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, args), true)
		if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Error != nil {
			t.Fatalf("clone plan = %+v: %v", plan.Targets, err)
		}
		batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash(args))
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	if batch := restore(old, "project-pinned"); batch.State != "succeeded" {
		t.Fatalf("alternate restore = %+v", batch.Items)
	}
	assertAction("revision-conflict", "connected")
	overview, err := s.ReviewPinnedRestoreOverview(ctx, workspace, manifest)
	if err != nil || len(overview.Rows) != 1 || overview.Rows[0].State != "connected" ||
		overview.Rows[0].ActualPath != "project-pinned" || overview.Rows[0].CurrentHead != old ||
		overview.Rows[0].Previous == nil || overview.Rows[0].Previous.State != "complete" {
		t.Fatalf("overview lost the verified alternate checkout: %+v: %v", overview, err)
	}
	if err := s.Validator.CheckTyped("restore-overview", overview, nil); err != nil {
		t.Fatal(err)
	}
	if got := gitFixture(t, filepath.Join(root, "project-pinned"), "rev-parse", "HEAD"); got != old {
		t.Fatalf("alternate checkout = %q, want %s", got, old)
	}
	if gitFixture(t, project, "rev-parse", "HEAD") != newHead || gitFixture(t, project, "branch", "--show-current") != "main" {
		t.Fatal("alternate restore moved the existing branch")
	}
	if draft, err := os.ReadFile(filepath.Join(project, "draft.txt")); err != nil || string(draft) != "preserve" {
		t.Fatalf("alternate restore changed the draft: %q: %v", draft, err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if local.Bindings[0].ActualPath != "project" || len(local.Bindings) != 1 {
		t.Fatalf("alternate restore changed bindings: %+v", local.Bindings)
	}
	if err := os.Rename(project, filepath.Join(t.TempDir(), "original")); err != nil {
		t.Fatal(err)
	}
	if err := setPinnedFixtureCatalog(t, s, workspace, true); err != nil {
		t.Fatal(err)
	}
	assertAction("bind", "choose-checkout")
	if err := os.Rename(filepath.Join(root, "project-pinned"), filepath.Join(t.TempDir(), "pinned")); err != nil {
		t.Fatal(err)
	}
	assertAction("clone", "preview-clone")
	missing := "0000000000000000000000000000000000000001"
	rejected := restore(missing, "")
	if rejected.State != "failed" || rejected.Items[0].Error == nil || rejected.Items[0].Error.Code != "RESOURCE_NOT_FOUND" {
		t.Fatalf("an unavailable commit was not rejected: %+v", rejected.Items)
	}
	if _, err := os.Stat(project); !os.IsNotExist(err) {
		t.Fatalf("an unavailable commit created the destination: %v", err)
	}
	retry, err := s.GitRetry(ctx, rejected.ID, []string{repository}, domain.ID("req"), domain.Hash("retry"), false)
	if err != nil || retry.Arguments["checkoutRevision"] != missing {
		t.Fatalf("retry lost the pin: %+v: %v", retry.Arguments, err)
	}
	latest := restore(old, "")
	if latest.State != "succeeded" {
		t.Fatalf("blank restore = %+v", latest.Items)
	}
	if gitFixture(t, project, "rev-parse", "HEAD") != old || gitFixture(t, project, "branch", "--show-current") != "" {
		t.Fatal("the blank project is not a detached checkout of the pinned commit")
	}
	assertAction("reuse", "connected")

	// Both are valid RFC3339Nano values. The earlier timestamp has a shorter fraction.
	if err := s.locked(ctx, true, func(data *os.Root) error {
		prior, e := s.readGitBatchFile(data, overview.Rows[0].Previous.OperationID)
		if e != nil {
			return e
		}
		prior.Started = "2026-01-01T12:00:00.1Z"
		latest.Started = "2026-01-01T12:00:00.11Z"
		if e = s.saveGit(data, prior); e != nil {
			return e
		}
		return s.saveGit(data, latest)
	}); err != nil {
		t.Fatal(err)
	}
	next, err := s.NextPinnedRestoreActions(ctx, workspace, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if attempt := next.progress["project"]; attempt == nil || attempt.OperationID != latest.ID {
		t.Fatalf("latest operation %s, got %+v", latest.ID, attempt)
	}
}

func setPinnedFixtureCatalog(t *testing.T, store *Store, workspace string, clear bool) error {
	t.Helper()
	return store.locked(t.Context(), true, func(data *os.Root) error {
		view, err := store.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		w, local := target.Find(workspace)
		w.Repositories[0].GitHub = &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "project"}
		if clear {
			local.Bindings = []domain.Binding{}
		}
		return store.commit(data, view, target)
	})
}
