package httpui

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func TestApprovedJobSeparatesAuthenticatedIntakeFromExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	s := fixture(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runApprovedJobs(ctx)
	}()
	defer func() { cancel(); <-done }()
	cookie, csrf := login(t, s)
	cookie.Name = "warigari_job_session"
	preview := s.app.Dispatch(ctx, application.Request{APIVersion: 1, RequestID: application.ID("req"), Command: "workspace.create",
		Mode: "plan", Arguments: map[string]any{"name": "Job fixture", "root": t.TempDir()}})
	if !preview.OK {
		t.Fatal(preview.Errors)
	}
	raw, _ := json.Marshal(preview.Data)
	var planned struct{ Plan struct{ ID string } }
	if err := json.Unmarshal(raw, &planned); err != nil || planned.Plan.ID == "" {
		t.Fatalf("missing plan ID: %s, %v", raw, err)
	}
	submit := application.JobRequest{APIVersion: 2, RequestID: application.ID("req"), Action: "submit",
		Intent: &application.JobIntent{Command: "plan.apply", Arguments: map[string]any{"planId": planned.Plan.ID}}}
	payload, _ := json.Marshal(submit)
	const endpoint = "/api/v2/jobs"
	if got := request(s, "POST", endpoint, string(payload), testOrigin, cookie, ""); got.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d", got.Code)
	}
	send := func(job application.JobRequest, want int) storage.ApprovedJob {
		t.Helper()
		data, _ := json.Marshal(job)
		response := request(s, "POST", endpoint, string(data), testOrigin, cookie, csrf)
		var body struct {
			APIVersion int
			Data       storage.ApprovedJob
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); response.Code != want || body.APIVersion != 2 || err != nil {
			t.Fatalf("unexpected job response: %d %s", response.Code, response.Body.String())
		}
		return body.Data
	}
	if job := send(submit, http.StatusAccepted); job.ID != submit.RequestID || job.State != "queued" {
		t.Fatalf("unexpected acceptance: %+v", job)
	}
	send(submit, http.StatusAccepted)
	different := submit
	different.Intent = &application.JobIntent{Command: "plan.apply", Arguments: map[string]any{"planId": application.ID("plan")}}
	send(different, http.StatusConflict)

	next := application.JobRequest{APIVersion: 2, RequestID: application.ID("req"), Action: "run", JobID: submit.RequestID}
	send(next, http.StatusAccepted)
	next.Action = "show"
	deadline := time.Now().Add(10 * time.Second)
	for {
		job := send(next, http.StatusOK)
		if job.State == "completed" {
			var outcome application.Result
			if err := json.Unmarshal(job.Result, &outcome); err != nil || !outcome.OK || outcome.Status != "succeeded" {
				t.Fatalf("underlying result: %s, %v", job.Result, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not complete: %+v", job)
		}
		time.Sleep(20 * time.Millisecond)
	}
	next.Action = "run"
	if job := send(next, http.StatusOK); job.State != "completed" {
		t.Fatal("rerunning the finished job replaced its outcome")
	}
}
