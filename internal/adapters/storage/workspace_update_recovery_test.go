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

func TestWorkspaceUpdateRetryAndCheckpointRecovery(t *testing.T) {
	ctx := t.Context()
	s, ws, ids := updateCheckouts(t, 2)
	v, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := v.Snapshot.Find(ws)
	failedDir := filepath.Join(local.Root, "project")
	otherDir := filepath.Join(local.Root, "project-01")
	remote := gitFixture(t, failedDir, "remote", "get-url", "origin")
	author := t.TempDir()
	gitFixture(t, local.Root, "clone", remote, author)
	publish := func() string {
		gitFixture(t, author, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "next")
		gitFixture(t, author, "push", "origin", "main")
		return gitFixture(t, author, "rev-parse", "HEAD")
	}
	initial := gitFixture(t, failedDir, "rev-parse", "HEAD")
	first := publish()
	plan, err := s.PrepareWorkspaceUpdateWithConcurrency(ctx, ws, true, 1)
	if err != nil || plan.State != "planned" {
		t.Fatal(plan, err)
	}
	_, err = s.RetryFailedUpdate(ctx, ws, plan.ID)
	requireCode(t, err, "PLAN_BLOCKED")
	original, err := s.loadUpdate(ctx, ws, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if filepath.Base(dir) == "project" && slices.Contains(args, "pull") {
			return nil, domain.Fail("GIT_FAILED", "Simulated failed pull.")
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	result, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	if err != nil || result.State != "complete" || len(result.Operations) != 2 {
		t.Fatal(result, err)
	}
	if gitFixture(t, otherDir, "rev-parse", "HEAD") != first || gitFixture(t, failedDir, "rev-parse", "HEAD") != initial {
		t.Fatal("unexpected partial update")
	}
	// Simulate losing the outer checkpoint after the Git journal was finalized.
	if err = s.saveUpdate(ctx, original); err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Error("recovering a recorded result must not run Git")
		return nil, domain.Fail("GIT_FAILED", "Unexpected replay.")
	}}
	// Item outcomes can reach disk before the pull batch is finalized.
	pullID := gitOperationID(original.Groups[0].PlanID)
	var finalized GitBatch
	if err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		finalized, err = s.readGitBatchFile(root, pullID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if finalized.State != "partially-succeeded" || finalized.Finished == nil {
		t.Fatalf("expected a finalized partial pull, got %s", finalized.State)
	}
	savePull := func(t *testing.T, batch GitBatch) {
		t.Helper()
		if err := s.locked(ctx, true, func(root *os.Root) error {
			return s.saveGit(root, batch)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, scenario := range []string{"before finalization", "missing finish time", "interrupted item", "inconsistent outcome"} {
		t.Run(scenario, func(t *testing.T) {
			batch := domain.Clone(finalized)
			switch scenario {
			case "before finalization":
				batch.State, batch.Finished = "running", nil
			case "missing finish time":
				batch.Finished = nil
			case "interrupted item":
				batch.Items[0].State = "interrupted"
				batch.State = "interrupted"
			case "inconsistent outcome":
				batch.State = "succeeded"
			}
			savePull(t, batch)
			for _, apply := range []bool{false, true} {
				_, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, apply)
				requireCode(t, err, "STATE_LOCKED")
				saved, err := s.loadUpdate(ctx, ws, plan.ID)
				if err != nil || domain.Hash(saved) != domain.Hash(original) {
					t.Fatalf("apply=%t advanced the checkpoint: %+v %v", apply, saved, err)
				}
			}
		})
	}
	savePull(t, finalized)
	mismatch := domain.Clone(original)
	mismatch.Groups[0].Fingerprint = domain.Hash("unrelated")
	if err = s.saveUpdate(ctx, mismatch); err != nil {
		t.Fatal(err)
	}
	_, err = s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	requireCode(t, err, "SCHEMA_INVALID")
	if err = s.saveUpdate(ctx, original); err != nil {
		t.Fatal(err)
	}
	latest, err := s.LatestWorkspaceUpdate(ctx, ws)
	if err != nil || domain.Hash(latest) != domain.Hash(result) {
		t.Fatalf("latest: %+v %v", latest, err)
	}
	replay, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	if err != nil || domain.Hash(replay) != domain.Hash(result) {
		t.Fatal(replay, err)
	}
	_, err = s.LatestWorkspaceUpdate(ctx, domain.ID("ws"))
	requireCode(t, err, "RESOURCE_NOT_FOUND")
	_, err = s.RetryFailedUpdate(ctx, domain.ID("ws"), plan.ID)
	requireCode(t, err, "RESOURCE_NOT_FOUND")
	// A changed worktree is held, even if the original failure was a pull.
	draft := filepath.Join(failedDir, "draft.txt")
	if err = os.WriteFile(draft, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Git = gitclient.New()
	held, err := s.RetryFailedUpdate(ctx, ws, plan.ID)
	if err != nil || len(held.Projects) != 1 || held.Projects[0].State != "dirty" || held.State != "complete" {
		t.Fatal(held, err)
	}
	if raw, err := os.ReadFile(draft); err != nil || string(raw) != "local" {
		t.Fatal("draft changed", err)
	}
	if err = os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	second := publish()
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if filepath.Base(dir) == "project-01" {
			t.Error("successful project was retried")
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	retry, err := s.RetryFailedUpdate(ctx, ws, plan.ID)
	if err != nil || retry.ID == plan.ID || retry.RetryOf != plan.ID || retry.Concurrency != 1 || len(retry.Projects) != 1 || retry.Projects[0].Target != second || retry.Projects[0].Path != "project" || !slices.Contains(ids, retry.Projects[0].ID) {
		t.Fatal(retry, err)
	}
	if gitFixture(t, failedDir, "rev-parse", "HEAD") != initial {
		t.Fatal("retry moved HEAD without approval")
	}
	done, err := s.WorkspaceUpdateResult(ctx, ws, retry.ID, true)
	if err != nil || done.Projects[0].State != "updated" || gitFixture(t, failedDir, "rev-parse", "HEAD") != second || gitFixture(t, otherDir, "rev-parse", "HEAD") != first {
		t.Fatal(done, err)
	}
	_, err = s.RetryFailedUpdate(ctx, ws, retry.ID)
	requireCode(t, err, "INVALID_ARGUMENT")
	prior, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, false)
	if err != nil || domain.Hash(prior) != domain.Hash(result) {
		t.Fatal("original report changed", err)
	}
}
