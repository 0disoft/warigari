package storage

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestRestoreOutcomeVerifiesPartialCloneAfterReopen(t *testing.T) {
	ctx := t.Context()
	s, root, workspace, repositories := cloneParentFixture(t, syncRemotes(t))
	plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{"repositoryIds": repositories}), true)
	if err != nil {
		t.Fatal(err)
	}
	failingStage := filepath.Join(plan.Root, filepath.FromSlash(cloneStagePath(gitOperationID(plan.Plan.ID), plan.Targets[1].Repository.ID)))
	run := s.Git.Run
	s.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "git" && slices.Contains(args, "clone") && dir == failingStage {
			return nil, domain.Fail("IO_FAILED", "The fixture clone could not complete.")
		}
		return run(ctx, tool, dir, args...)
	}
	batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash("partial clone"))
	if err != nil || len(batch.Items) != 2 || batch.Items[0].State != "succeeded" || batch.Items[1].State != "failed" {
		t.Fatalf("expected partial result: %+v, %v", batch.Items, err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{plan.Plan.ID, ""} {
		outcome, err := reopened.RestoreOutcome(ctx, workspace, query)
		if err != nil || outcome.Clone == nil || outcome.Clone.OperationID != batch.ID {
			t.Fatalf("lost the recorded outcome: %+v, %v", outcome, err)
		}
		items := outcome.Clone.Items
		if items[0].State != "connected" || items[1].State != "failed" || items[1].Error == nil ||
			items[1].Error.Code != "IO_FAILED" {
			t.Fatalf("partial result was misreported: %+v", items)
		}
	}
	gitFixture(t, filepath.Join(root, filepath.FromSlash(plan.Targets[0].Path)), "remote", "set-url", "origin", "https://github.com/other/project.git")
	outcome, err := reopened.RestoreOutcome(ctx, workspace, plan.Plan.ID)
	if err != nil || outcome.Clone == nil || outcome.Clone.Items[0].State != "unconfirmed" ||
		outcome.Clone.Items[0].JournalState != "succeeded" {
		t.Fatalf("old success overrode current repository evidence: %+v, %v", outcome, err)
	}
}
