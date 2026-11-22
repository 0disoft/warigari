package application

import (
	"context"
	"testing"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestWorkspacePlanShowAndCancelRequireMatchingExplicitScope(t *testing.T) {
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

	createWorkspace := func(name string) string {
		t.Helper()
		receipt, err := store.Execute(ctx, storage.Change{
			Command: "workspace.create", RequestID: domain.ID("req"), RequestDigest: domain.Hash(name),
			Arguments: map[string]any{"name": name, "root": t.TempDir()},
		})
		if err != nil {
			t.Fatal(err)
		}
		return receipt.WorkspaceID
	}
	owner := createWorkspace("Owner")
	other := createWorkspace("Other")
	plan, err := store.Prepare(ctx, storage.Change{
		Command: "category.add", WorkspaceID: owner, RequestID: domain.ID("req"), RequestDigest: domain.Hash("category"),
		Arguments: map[string]any{"name": "Planned", "parentId": nil},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	call := func(command, workspace string) Result {
		return service.Dispatch(ctx, Request{
			APIVersion: APIVersion, RequestID: domain.ID("req"), Command: command,
			Mode: "execute", WorkspaceID: workspace, Arguments: map[string]any{"planId": plan.Plan.ID},
		})
	}
	for _, command := range []string{"plan.show", "plan.cancel"} {
		result := call(command, other)
		if result.OK || len(result.Errors) != 1 || result.Errors[0].Code != "PLAN_BLOCKED" {
			t.Errorf("%s accepted mismatched workspace: %+v", command, result)
		}
	}
	for _, scope := range []string{owner, ""} {
		result := call("plan.show", scope)
		if !result.OK || result.Data.(map[string]any)["plan"].(storage.Plan).State != "ready" {
			t.Fatalf("original plan was changed or unavailable: %+v", result)
		}
	}
	if result := call("plan.cancel", owner); !result.OK {
		t.Fatalf("owning workspace could not cancel: %+v", result)
	}
	result := call("plan.show", "")
	if !result.OK || result.Data.(map[string]any)["plan"].(storage.Plan).State != "cancelled" {
		t.Fatalf("expected successful cancellation: %+v", result)
	}
}
