package application

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestApprovedJobReportsCancelledPlanFailureOnRunAndReplay(t *testing.T) {
	ctx := t.Context()
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	service := New()
	store, err := service.stateStore()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	created, err := store.Execute(ctx, storage.Change{
		Command: "workspace.create", RequestID: ID("req"), RequestDigest: domain.Hash(root),
		Arguments: map[string]any{"name": "Fixture", "root": root},
	})
	if err != nil {
		t.Fatal(err)
	}
	workspace := created.WorkspaceID
	plan, err := store.Prepare(ctx, storage.Change{
		Command: "category.add", WorkspaceID: workspace, RequestID: ID("req"), RequestDigest: domain.Hash("Planned"),
		Arguments: map[string]any{"name": "Planned", "parentId": nil},
	}, true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("expected ready plan: %s, %v", plan.Plan.State, err)
	}
	id := ID("req")
	intent := JobIntent{Command: "plan.apply", WorkspaceID: workspace, Arguments: map[string]any{"planId": plan.Plan.ID}}
	accepted := service.DispatchJob(ctx, JobRequest{APIVersion: 2, RequestID: id, Action: "submit", Intent: &intent})
	queued, ok := accepted.Data.(storage.ApprovedJob)
	if !accepted.OK || accepted.Status != "accepted" || !ok || queued.ID != id || queued.State != "queued" {
		t.Fatalf("job was not queued: %+v", accepted)
	}
	if err := store.Cancel(ctx, plan.Plan.ID, workspace); err != nil {
		t.Fatal(err)
	}

	var original string
	for _, action := range []string{"run", "show", "run"} {
		requestID := ID("req")
		result := service.DispatchJob(ctx, JobRequest{APIVersion: 2, RequestID: requestID, Action: action, JobID: id})
		job, ok := result.Data.(storage.ApprovedJob)
		if result.APIVersion != 2 || result.RequestID != requestID || !ok || job.ID != id || job.State != "completed" {
			t.Fatalf("%s did not return the completed job: %+v", action, result)
		}
		var outcome Result
		if err := json.Unmarshal(job.Result, &outcome); err != nil || outcome.OK || outcome.Status != "failed" || len(outcome.Errors) != 1 || outcome.Errors[0].Code != "PLAN_BLOCKED" {
			t.Fatalf("%s lost the plan failure: %s, %v", action, job.Result, err)
		}
		if action == "show" {
			if !result.OK || result.Status != "succeeded" || len(result.Errors) != 0 {
				t.Fatalf("failed to inspect completed job: %+v", result)
			}
		} else if result.OK || result.Status != outcome.Status || len(result.Errors) != 1 || result.Errors[0] != outcome.Errors[0] {
			t.Fatalf("run did not propagate the command failure: %+v", result)
		}
		if original == "" {
			original = domain.Hash(job.Result)
		} else if domain.Hash(job.Result) != original {
			t.Fatalf("%s changed the stored outcome", action)
		}
		if _, err := os.Stat(filepath.Join(root, "Planned")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: expected no placement, got %v", action, err)
		}
	}
}
