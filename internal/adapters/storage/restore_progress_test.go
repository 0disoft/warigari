package storage

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

const restoreCloneExitCode = 72
const restoreCloneURL = "https://github.com/fixture/project.git"

func TestRestoreProgressRecoversCloneAfterProcessExit(t *testing.T) {
	store, root, workspaceID, repoID := gitWorkspace(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	checkout := filepath.Join(root, "project")
	remote := gitFixture(t, checkout, "remote", "get-url", "origin")
	if err := os.Rename(checkout, filepath.Join(t.TempDir(), "source-checkout")); err != nil {
		t.Fatal(err)
	}
	if err := store.locked(ctx, true, func(data *os.Root) error {
		view, err := store.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		workspace, local := target.Find(workspaceID)
		workspace.Repositories[0].GitHub = &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "project"}
		local.Bindings = []domain.Binding{}
		return store.commit(data, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	empty := ""
	selection, err := store.RestoreProjects(ctx, workspaceID, &empty, []string{repoID})
	if err != nil {
		t.Fatal(err)
	}
	guidance, err := store.NextRestoreActions(ctx, workspaceID, selection.Revision, nil)
	if err != nil || len(guidance.Actions) != 1 || guidance.Actions[0].Kind != "preview-clone" ||
		len(guidance.CloneGroups) != 1 || len(guidance.CloneGroups[0]) != 1 || guidance.CloneGroups[0][0] != repoID {
		t.Fatalf("empty workspace did not offer a clone: %+v: %v", guidance, err)
	}
	_, err = store.NextRestoreActions(ctx, workspaceID, domain.Digest(nil), nil)
	requireCode(t, err, "PLAN_STALE")
	plan, err := store.GitPrepare(ctx, change("repo.clone", workspaceID, map[string]any{"repositoryIds": []string{repoID}}), true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("clone plan = %s: %v", plan.Plan.State, err)
	}
	requireCode(t, store.RecordRestoreApproval(ctx, workspaceID, domain.Digest(nil), plan.Plan.ID), "PLAN_STALE")
	if err := store.RecordRestoreApproval(ctx, workspaceID, selection.Revision, plan.Plan.ID); err != nil {
		t.Fatal(err)
	}
	before, err := store.RestoreProgress(ctx, workspaceID, "")
	if err != nil || len(before.Groups) != 1 || before.Groups[0].State != "needs-review" || before.Groups[0].OperationID != "" {
		t.Fatalf("approved without journal = %+v: %v", before, err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := exec.CommandContext(ctx, binary, "-test.run=^TestRestoreCloneExitWorker$")
	worker.Env = append(os.Environ(), "WARIGARI_TEST_RESTORE_DATA="+store.Directory,
		"WARIGARI_TEST_RESTORE_PLAN="+plan.Plan.ID, "WARIGARI_TEST_RESTORE_REMOTE="+remote)
	output, err := worker.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != restoreCloneExitCode {
		t.Fatalf("worker did not exit after publishing the checkout: %v\n%s", err, output)
	}
	head := gitFixture(t, checkout, "rev-parse", "HEAD")
	reopened, err := New(store.Directory, store.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Error("reopening progress or reapplying a known plan started another Git subprocess")
		return nil, errors.New("unexpected Git")
	}}
	reviewed, err := reopened.ReviewRestoreOverview(ctx, workspaceID, selection.Revision, nil, false)
	if err != nil || len(reviewed.Rows) != 1 || reviewed.Rows[0].State != "connected" || len(reviewed.CloneGroups) != 0 ||
		reviewed.Rows[0].Previous == nil || reviewed.Rows[0].Previous.OperationID != gitOperationID(plan.Plan.ID) ||
		reviewed.Rows[0].Previous.State != "complete" {
		t.Fatalf("overview did not recover the published checkout: %+v: %v", reviewed, err)
	}
	progress, err := reopened.RestoreProgress(ctx, workspaceID, selection.Revision)
	if err != nil || len(progress.Groups) != 1 || progress.Groups[0].State != "complete" ||
		progress.Groups[0].OperationID != gitOperationID(plan.Plan.ID) || progress.Groups[0].Items[0].State != "complete" {
		t.Fatalf("reopened progress = %+v: %v", progress, err)
	}
	if err := reopened.RecordRestoreApproval(ctx, workspaceID, selection.Revision, plan.Plan.ID); err != nil {
		t.Fatal(err)
	}
	replay, err := reopened.GitApply(ctx, plan, domain.ID("req"), domain.Hash("lost-reply retry"))
	if err != nil || replay.ID != progress.Groups[0].OperationID || replay.State != "succeeded" {
		t.Fatalf("replay = %+v: %v", replay, err)
	}
	guidance, err = reopened.NextRestoreActions(ctx, workspaceID, selection.Revision, nil)
	if err != nil || len(guidance.CloneGroups) != 0 || len(guidance.Actions) != 1 || guidance.Actions[0].Kind != "connected" {
		t.Fatalf("fresh review offered completed work: %+v: %v", guidance, err)
	}
	if next := gitFixture(t, checkout, "rev-parse", "HEAD"); next != head {
		t.Fatalf("checkout changed from %s to %s", head, next)
	}
}

func TestRestoreCloneExitWorker(t *testing.T) {
	directory := os.Getenv("WARIGARI_TEST_RESTORE_DATA")
	if directory == "" {
		return
	}
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	store, err := New(directory, validator)
	if err != nil {
		t.Fatal(err)
	}
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		clone := false
		for i, arg := range args {
			if arg == restoreCloneURL {
				args[i], clone = os.Getenv("WARIGARI_TEST_RESTORE_REMOTE"), true
			}
		}
		out, err := gitclient.Execute(ctx, tool, dir, args...)
		if clone && err == nil {
			gitFixture(t, dir, "remote", "set-url", "origin", restoreCloneURL)
		}
		return out, err
	}}
	plan, err := store.GitPlan(t.Context(), os.Getenv("WARIGARI_TEST_RESTORE_PLAN"))
	if err != nil || plan == nil {
		t.Fatalf("could not load approved plan: %v", err)
	}
	store.Fault = func(point string) error {
		if point == "after-intent" {
			os.Exit(restoreCloneExitCode)
		}
		return nil
	}
	_, err = store.GitApply(t.Context(), *plan, domain.ID("req"), domain.Hash("restore worker"))
	t.Fatalf("clone did not reach the worker exit checkpoint: %v", err)
}
