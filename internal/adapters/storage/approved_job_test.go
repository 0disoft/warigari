package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestApprovedJobReopenMarksUnknownExecutionInterrupted(t *testing.T) {
	ctx := t.Context()
	s, _ := fixtureStore(t)
	id := domain.ID("req")
	intent, err := json.Marshal(map[string]any{"command": "plan.apply", "arguments": map[string]any{"planId": domain.ID("plan")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitApprovedJob(ctx, id, intent); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("worker stopped after acceptance")
	if _, err := s.RunApprovedJob(ctx, id, func(_ context.Context, job ApprovedJob) (json.RawMessage, error) {
		if current, err := s.ApprovedJob(ctx, job.ID); err != nil || current.State != "running" {
			t.Fatalf("work began without a durable running record: %+v, %v", current, err)
		}
		return nil, stopped
	}); !errors.Is(err, stopped) {
		t.Fatalf("expected interrupted worker: %v", err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := reopened.ApprovedJob(ctx, id)
	if err != nil || observed.State != "interrupted" || len(observed.Result) != 0 {
		t.Fatalf("show did not recognize the interruption: %+v, %v", observed, err)
	}
	for range 2 {
		job, err := reopened.RunApprovedJob(ctx, id, func(context.Context, ApprovedJob) (json.RawMessage, error) {
			t.Fatal("an uncertain operation was replayed")
			return nil, nil
		})
		if err != nil || job.State != "interrupted" || len(job.Result) != 0 {
			t.Fatalf("reopened job: %+v, %v", job, err)
		}
	}
}

func TestApprovedJobKeepsCommittedResultWhenCallerCancels(t *testing.T) {
	ctx := t.Context()
	s, root, workspace := registeredFixture(t)
	plan, err := s.Prepare(ctx, change("category.add", workspace, map[string]any{"name": "Approved", "parentId": nil}), true)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := json.Marshal(map[string]any{"command": "plan.apply", "workspaceId": workspace, "arguments": map[string]any{"planId": plan.Plan.ID}})
	if err != nil {
		t.Fatal(err)
	}
	id := domain.ID("req")
	if _, err := s.SubmitApprovedJob(ctx, id, intent); err != nil {
		t.Fatal(err)
	}
	worker, cancel := context.WithCancel(ctx)
	defer cancel()
	var outcome json.RawMessage
	finished, err := s.RunApprovedJob(worker, id, func(runCtx context.Context, job ApprovedJob) (json.RawMessage, error) {
		requestID := domain.StableID("req", []string{"approved-job", job.ID})
		receipt, err := s.Apply(runCtx, plan.Plan.ID, requestID, domain.Hash(intent), workspace)
		if err != nil {
			return nil, err
		}
		outcome, err = json.Marshal(map[string]any{"apiVersion": 1, "requestId": requestID, "ok": true, "status": "succeeded", "data": map[string]any{"receipt": receipt}, "errors": []string{}})
		cancel()
		return outcome, err
	})
	check := func(job ApprovedJob, err error) {
		t.Helper()
		if err != nil || job.ID != id || job.State != "completed" || len(outcome) == 0 || domain.Hash(job.Result) != domain.Hash(outcome) {
			t.Fatalf("lost completed result: %+v, %v", job, err)
		}
	}
	check(finished, err)
	if info, err := os.Stat(filepath.Join(root, "Approved")); err != nil || !info.IsDir() {
		t.Fatalf("missing approved folder: %v", err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	check(reopened.ApprovedJob(ctx, id))
	check(reopened.SubmitApprovedJob(ctx, id, intent))
	check(reopened.RunApprovedJob(ctx, id, func(context.Context, ApprovedJob) (json.RawMessage, error) {
		t.Fatal("completed file placement was executed again")
		return nil, nil
	}))
}
