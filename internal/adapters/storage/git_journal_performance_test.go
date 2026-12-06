package storage

import (
	"context"
	"fmt"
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
	info, err := os.Stat(journal)
	if err != nil {
		t.Fatal(err)
	}
	history.Version = 9
	raw, err := domain.Encode(history)
	if err != nil || int64(len(raw)) != info.Size() {
		t.Fatalf("corruption fixture must preserve the journal's size: %v", err)
	}
	if err = os.WriteFile(journal, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(journal, info.ModTime(), info.ModTime()); err != nil {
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

func BenchmarkGitCheckpointWithRetainedHistory(b *testing.B) {
	ctx := b.Context()
	validator, err := domain.DefaultValidator()
	if err != nil {
		b.Fatal(err)
	}
	s, err := New(filepath.Join(b.TempDir(), "data"), validator)
	if err != nil {
		b.Fatal(err)
	}
	receipt, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Fixture", "root": b.TempDir()}))
	if err != nil {
		b.Fatal(err)
	}
	if err := s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		target := view.Snapshot
		workspace, _ := target.Find(receipt.WorkspaceID)
		for i := range 400 {
			workspace.Repositories = append(workspace.Repositories, domain.Repository{
				ID: domain.ID("repo"), DirectoryName: fmt.Sprintf("project-%03d", i),
			})
		}
		return s.commit(root, view, target)
	}); err != nil {
		b.Fatal(err)
	}
	plan, err := s.GitPrepare(ctx, change("repo.clone", receipt.WorkspaceID, map[string]any{
		"github": "developer/fixture", "directoryName": "clone-target", "categoryId": nil,
	}), false)
	if err != nil || len(plan.Targets) != 1 {
		b.Fatalf("Git plan: %v, %v", plan.Targets, err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	active := GitBatch{
		Format: "warigari.git-batch", Version: 1, ID: gitOperationID(plan.Plan.ID), Plan: plan, DeviceID: plan.Plan.DeviceID,
		State: "running", Started: now, RequestID: domain.ID("req"), Digest: domain.Hash("active"),
		Items: []GitItem{{EntityID: plan.Targets[0].Repository.ID, State: "running"}},
	}
	const retained = 80
	historicalBytes := 0
	if err := s.locked(ctx, true, func(root *os.Root) error {
		if err := s.saveGit(root, active); err != nil {
			return err
		}
		history := active
		history.State, history.Finished = "succeeded", &now
		history.Items = []GitItem{{EntityID: active.Items[0].EntityID, State: "succeeded"}}
		for range retained {
			history.ID, history.RequestID = domain.ID("op"), domain.ID("req")
			raw, err := domain.Encode(history)
			if err != nil {
				return err
			}
			if err := root.WriteFile("git-operations/"+history.ID+".json", raw, 0600); err != nil {
				return err
			}
			historicalBytes += len(raw)
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	checkpoint := func(batch *GitBatch) error {
		batch.Cancel = !batch.Cancel
		return nil
	}
	if _, err := s.updateGit(ctx, active.ID, checkpoint); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.updateGit(ctx, active.ID, checkpoint); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(historicalBytes)/(1<<20), "retained-MiB")
}
