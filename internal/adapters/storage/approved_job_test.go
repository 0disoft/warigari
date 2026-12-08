package storage

import (
	"context"
	"encoding/json"
	"errors"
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
