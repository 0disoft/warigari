package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
	"warigari/internal/domain"
)

func TestGitJournalLookupDetectsChangedHistory(t *testing.T) {
	ctx := context.Background()
	s, _, workspace, repo := gitWorkspace(t)
	plan, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{repo}}), false)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	current := GitBatch{
		Format: "warigari.git-batch", Version: 1, ID: gitOperationID(plan.Plan.ID), Plan: plan, DeviceID: plan.Plan.DeviceID,
		State: "running", Started: now, RequestID: domain.ID("req"), Digest: domain.Hash("current"),
		Items: []GitItem{{EntityID: repo, State: "running"}}, Cancel: true,
	}
	history := domain.Clone(current)
	history.ID, history.RequestID = domain.ID("op"), domain.ID("req")
	history.State, history.Items[0].State, history.Finished = "succeeded", "succeeded", &now
	err = s.locked(ctx, true, func(root *os.Root) error {
		if err := s.saveGit(root, history); err != nil {
			return err
		}
		return s.saveGit(root, current)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.updateGit(ctx, current.ID, func(*GitBatch) error { return nil }); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(s.Directory, "git-operations", history.ID+".json")
	if err = os.WriteFile(journal, []byte(`{"format":"warigari.git-batch","schemaVersion":999}`), 0600); err != nil {
		t.Fatal(err)
	}
	if stop, err := s.gitCancellationRequested(ctx, current.ID); err != nil || !stop {
		t.Fatalf("poll could not read the current cancellation: %t, %v", stop, err)
	}
	progress, err := s.GitProgress(ctx, plan.Plan.ID)
	if err != nil || progress == nil || progress.ID != current.ID || len(progress.Items) != 1 || progress.Items[0].State != "running" {
		t.Fatalf("progress could not read only the requested journal: %+v, %v", progress, err)
	}
	_, err = s.updateGit(ctx, current.ID, func(*GitBatch) error {
		t.Error("historical corruption must block checkpoint writes")
		return nil
	})
	requireCode(t, err, "SCHEMA_UNSUPPORTED")
}
