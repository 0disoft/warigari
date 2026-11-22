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

func TestFailedCloneHistoryAllowsMovingTheWorkspaceRoot(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, _ := gitWorkspace(t)
	plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
		"github": "developer/fixture", "directoryName": "not-cloned",
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, directory string, args ...string) ([]byte, error) {
		if slices.Contains(args, "clone") {
			return nil, domain.Fail("NETWORK_FAILED", "Fixture transport failure.")
		}
		return gitclient.Execute(ctx, tool, directory, args...)
	}}
	batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash("failed clone"))
	if err != nil || batch.State != "failed" || len(batch.Items) != 1 || batch.Items[0].StageIdentity == "" || batch.Items[0].Published {
		t.Fatalf("expected a failed clone with staging evidence: %s, %v", batch.State, err)
	}
	moved := filepath.Join(filepath.Dir(root), "moved-projects")
	if err = os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, change("workspace.set-root", workspace, map[string]any{
		"root": moved, "reconcileBindings": true,
	})); err != nil {
		t.Fatalf("old clone evidence blocked changing the root: %v", err)
	}
	rows, err := s.GitOperations(ctx, "", "list")
	if err != nil || len(rows) != 1 || domain.Hash(rows[0]) != domain.Hash(batch) {
		t.Fatalf("failed clone history could not be read intact: %v", err)
	}
	if _, err = os.Stat(filepath.Join(moved, filepath.FromSlash(cloneStagePath(batch.ID, batch.Items[0].EntityID)))); err != nil {
		t.Fatalf("clone staging evidence was not preserved: %v", err)
	}
}
