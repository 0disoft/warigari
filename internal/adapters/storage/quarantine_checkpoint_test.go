package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestQuarantineCheckpointRetainsOnlyPendingSubtrees(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	first := addCategory(t, s, workspace, "Group", nil)
	child := addCategory(t, s, workspace, "Nested", &first)
	second := addCategory(t, s, workspace, "Group-extra", nil)
	plan, err := s.Prepare(ctx, change("workspace.remove", workspace, map[string]any{"removalPolicy": "quarantine"}), true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("quarantine plan: %s, %v", plan.Plan.State, err)
	}
	s.Fault = func(point string) error {
		if point == "after-file-checkpoint" {
			return errors.New("fixture interruption")
		}
		return nil
	}
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("run quarantine"))
	s.Fault = nil
	if err == nil {
		t.Fatal("quarantine did not interrupt")
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if local == nil || len(local.Bindings) != 1 || local.Bindings[0].EntityID != second ||
		!local.Bindings[0].Orphaned || local.Bindings[0].ActualPath != "Group-extra" {
		t.Fatalf("wrong bindings after the first completed quarantine: %+v", local)
	}
	if _, err = os.Stat(filepath.Join(root, "Group")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first folder was not quarantined: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, "Group-extra")); err != nil {
		t.Fatalf("pending folder is unavailable: %v", err)
	}
	if _, err = s.Operate(ctx, plan.File.OperationID, "resume"); err != nil {
		t.Fatal(err)
	}
	view, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local = view.Snapshot.Find(workspace)
	if local != nil {
		t.Fatal("completed workspace quarantine retained bindings")
	}
	if _, err = os.Stat(filepath.Join(root, ".warigari", "trash", plan.File.OperationID, first, "Nested")); err != nil {
		t.Fatalf("quarantined descendant %s was not preserved: %v", child, err)
	}
}
