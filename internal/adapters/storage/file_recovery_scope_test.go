package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestUnavailableFileRecoveryRootDoesNotBlockAnotherWorkspace(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	otherRoot := t.TempDir()
	other, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Other", "root": otherRoot}))
	if err != nil {
		t.Fatal(err)
	}
	first := addCategory(t, s, workspace, "Source", nil)
	second := addCategory(t, s, other.WorkspaceID, "Independent", nil)
	interrupt := func(workspaceID, category, name string) string {
		t.Helper()
		plan, err := s.Prepare(ctx, change("category.rename", workspaceID, map[string]any{"categoryId": category, "name": name}), true)
		if err != nil {
			t.Fatal(err)
		}
		s.Fault = func(stage string) error {
			if stage == "after-file-move" {
				return errors.New("lost file move reply")
			}
			return nil
		}
		_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(name))
		s.Fault = nil
		if err == nil {
			t.Fatal("file move was not interrupted")
		}
		return plan.File.OperationID
	}
	firstOp := interrupt(workspace, first, "Moved")
	away := filepath.Join(t.TempDir(), "offline")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(away, root) })

	view, err := s.Load(ctx)
	if err != nil {
		t.Fatalf("the stored snapshot is unreadable with a workspace offline: %v", err)
	}
	if w, _ := view.Snapshot.Find(other.WorkspaceID); w == nil {
		t.Fatal("the healthy workspace was unavailable")
	}
	shown, err := s.Operate(ctx, firstOp, "show")
	if err != nil {
		t.Fatal(err)
	}
	op := shown["operation"].(Operation)
	if op.State != "interrupted" || len(op.Errors) == 0 || op.Errors[len(op.Errors)-1].Code != "PATH_INVALID" {
		t.Fatalf("missing recovery diagnostic: %+v", op)
	}
	_, err = s.Execute(ctx, change("category.add", workspace, map[string]any{"name": "Blocked", "parentId": nil}))
	requireCode(t, err, "STATE_LOCKED")
	_, err = s.Operate(ctx, firstOp, "cancel")
	requireCode(t, err, "PATH_INVALID")

	secondOp := interrupt(other.WorkspaceID, second, "Other-moved")
	if _, err := s.Operate(ctx, secondOp, "cancel"); err != nil {
		t.Fatalf("the online workspace could not record its completed step and cancel: %v", err)
	}
	if _, err := s.Execute(ctx, change("workspace.select", other.WorkspaceID, map[string]any{})); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Operate(ctx, firstOp, "resume"); err != nil {
		t.Fatalf("the recovered workspace could not resume after an unrelated snapshot write: %v", err)
	}
	view, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ workspace, category, root, want string }{
		{workspace, first, root, "Moved"},
		{other.WorkspaceID, second, otherRoot, "Other-moved"},
	} {
		_, local := view.Snapshot.Find(item.workspace)
		if b := binding(local, item.category); b == nil || b.ActualPath != item.want || b.AppliedRevision == nil {
			t.Fatalf("lost verified binding %s: %+v", item.want, b)
		}
		if _, err := os.Stat(filepath.Join(item.root, item.want)); err != nil {
			t.Fatal(err)
		}
	}
	if view.Snapshot.Local.ActiveID == nil || *view.Snapshot.Local.ActiveID != other.WorkspaceID {
		t.Fatal("recovery reverted the independent workspace selection")
	}
}
