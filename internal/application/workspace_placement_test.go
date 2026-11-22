package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestWorkspaceListReportsUnboundProjects(t *testing.T) {
	ctx := context.Background()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.New(t.TempDir(), validator)
	if err != nil {
		t.Fatal(err)
	}
	service := New()
	service.Store = store

	root := t.TempDir()
	created, err := store.Execute(ctx, storage.Change{
		Command: "workspace.create", RequestID: domain.ID("req"), RequestDigest: domain.Hash("workspace"),
		Arguments: map[string]any{"name": "Fixture", "root": root},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Execute(ctx, storage.Change{
		Command: "category.add", WorkspaceID: created.WorkspaceID,
		RequestID: domain.ID("req"), RequestDigest: domain.Hash("category"),
		Arguments: map[string]any{"name": "Bound", "parentId": nil},
	}); err != nil {
		t.Fatal(err)
	}

	list := func() map[string]any {
		t.Helper()
		res := service.Dispatch(ctx, Request{
			APIVersion: 1, RequestID: domain.ID("req"), Command: "workspace.list", Mode: "execute",
			Arguments: map[string]any{},
		})
		if !res.OK {
			t.Fatal(res.Errors)
		}
		return res.Data.(map[string]any)["workspaces"].([]map[string]any)[0]
	}
	if row := list(); row["hasUnapplied"] != false {
		t.Fatalf("fully placed workspace was reported as pending: %v", row)
	}

	view, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	workspace, local := view.Snapshot.Find(created.WorkspaceID)
	workspace.Repositories = append(workspace.Repositories, domain.Repository{
		ID: domain.ID("repo"), DirectoryName: "Pending",
		GitHub: &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "pending"},
	})
	revision := view.Snapshot.CatalogRevision()
	local.TargetRevision = &revision
	local.Bindings[0].AppliedRevision = &revision
	view.Snapshot.Refresh()
	raw, err := domain.Encode(view.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Directory, "state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	if row := list(); row["hasUnapplied"] != true || row["bindingCount"] != 1 {
		t.Fatalf("unbound repository did not make the workspace pending: %v", row)
	}
}
