package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestDispatchResumesInterruptedFileOperation(t *testing.T) {
	ctx := context.Background()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	store, err := storage.New(t.TempDir(), validator)
	if err != nil {
		t.Fatal(err)
	}
	service := New()
	service.Store = store
	run := func(command, workspace, mode string, args map[string]any) Result {
		return service.Dispatch(ctx, Request{
			APIVersion: 1, RequestID: domain.ID("req"), Command: command, WorkspaceID: workspace,
			Mode: mode, Arguments: args,
		})
	}
	created := run("workspace.create", "", "execute", map[string]any{"name": "Fixture", "root": root})
	if !created.OK {
		t.Fatal(created.Errors)
	}
	workspace := created.Data.(map[string]any)["receipt"].(domain.Receipt).WorkspaceID
	preview := run("category.add", workspace, "plan", map[string]any{"name": "Pending", "parentId": nil})
	if !preview.OK {
		t.Fatal(preview.Errors)
	}
	plan := preview.Data.(map[string]any)["plan"].(storage.Plan)
	store.Fault = func(point string) error {
		if point == "file-intent" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	interrupted := run("plan.apply", workspace, "execute", map[string]any{"planId": plan.ID})
	store.Fault = nil
	if interrupted.OK {
		t.Fatal("the fixture did not interrupt the operation")
	}
	data, ok := interrupted.Data.(map[string]any)
	if !ok || data["operationId"] == nil {
		t.Fatalf("interrupted response did not identify a journal: %v", interrupted.Errors)
	}
	id := data["operationId"].(string)
	recovered := run("operation.resume", "", "execute", map[string]any{"operationId": id})
	if !recovered.OK {
		t.Fatal(recovered.Errors)
	}
	if _, err = os.Stat(filepath.Join(root, "Pending")); err != nil {
		t.Fatal(err)
	}

	missing := run("operation.resume", "", "execute", map[string]any{"operationId": domain.ID("op")})
	if missing.OK || len(missing.Errors) != 1 || missing.Errors[0].Code != "RESOURCE_NOT_FOUND" {
		t.Fatalf("expected the same public error for an unknown operation: %+v", missing)
	}
}
