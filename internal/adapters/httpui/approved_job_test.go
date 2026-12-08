package httpui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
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
	const sessionEndpoint = "/api/v1/session/jobs"
	if got := request(s, "POST", sessionEndpoint, "", testOrigin, cookie, ""); got.Code != http.StatusForbidden {
		t.Fatalf("job session accepted without CSRF: %d", got.Code)
	}
	enabled := request(s, "POST", sessionEndpoint, "", testOrigin, cookie, csrf)
	cookies := enabled.Result().Cookies()
	if enabled.Code != http.StatusNoContent || len(cookies) != 1 || cookies[0].Name != "warigari_job_session" ||
		cookies[0].Path != "/api/v2" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("job session did not retain cookie protections: %d %+v", enabled.Code, cookies)
	}
	jobCookie := cookies[0]
	root := t.TempDir()
	dispatch := func(command, mode, workspace string, args map[string]any) application.Result {
		return s.app.Dispatch(ctx, application.Request{APIVersion: 1, RequestID: application.ID("req"), Command: command,
			Mode: mode, WorkspaceID: workspace, Arguments: args})
	}
	created := dispatch("workspace.create", "execute", "", map[string]any{"name": "Job fixture", "root": root})
	if !created.OK {
		t.Fatal(created.Errors)
	}
	workspace := created.Data.(map[string]any)["receipt"].(domain.Receipt).WorkspaceID
	migration := dispatch("catalog.migrate", "plan", "", map[string]any{})
	if !migration.OK {
		t.Fatal(migration.Errors)
	}
	applied := dispatch("catalog.migrate", "execute", "", map[string]any{"review": migration.Data.(storage.CatalogMigration).Review})
	if !applied.OK {
		t.Fatal(applied.Errors)
	}
	preview := dispatch("category.add", "plan", workspace, map[string]any{"name": "Approved", "parentId": nil})
	if !preview.OK {
		t.Fatal(preview.Errors)
	}
	raw, _ := json.Marshal(preview.Data)
	var planned struct{ Plan struct{ ID string } }
	if err := json.Unmarshal(raw, &planned); err != nil || planned.Plan.ID == "" {
		t.Fatalf("missing plan ID: %s, %v", raw, err)
	}
	legacy := application.Request{APIVersion: 1, RequestID: application.ID("req"), Command: "plan.apply", Mode: "execute",
		WorkspaceID: workspace, Arguments: map[string]any{"planId": planned.Plan.ID}}
	legacyPayload, _ := json.Marshal(legacy)
	blocked := request(s, "POST", "/api/v1/commands", string(legacyPayload), testOrigin, cookie, csrf)
	var blockedResult application.Result
	if err := json.Unmarshal(blocked.Body.Bytes(), &blockedResult); err != nil || blocked.Code != http.StatusConflict ||
		len(blockedResult.Errors) != 1 || blockedResult.Errors[0].Code != "JOB_REQUIRED" {
		t.Fatalf("unapproved v1 apply: %d %s", blocked.Code, blocked.Body.String())
	}
	submit := application.JobRequest{APIVersion: 2, RequestID: application.ID("req"), Action: "submit",
		Intent: &application.JobIntent{Command: "plan.apply", WorkspaceID: workspace, Arguments: map[string]any{"planId": planned.Plan.ID}}}
	payload, _ := json.Marshal(submit)
	const endpoint = "/api/v2/jobs"
	if got := request(s, "POST", endpoint, string(payload), testOrigin, jobCookie, ""); got.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d", got.Code)
	}
	send := func(job application.JobRequest, want int) storage.ApprovedJob {
		t.Helper()
		data, _ := json.Marshal(job)
		response := request(s, "POST", endpoint, string(data), testOrigin, jobCookie, csrf)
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
	placed := filepath.Join(root, "Approved")
	if _, err := os.Stat(placed); !os.IsNotExist(err) {
		t.Fatalf("intake performed the file placement: %v", err)
	}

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
	if info, err := os.Stat(placed); err != nil || !info.IsDir() {
		t.Fatalf("approved job did not place the directory: %v", err)
	}
	if ended := request(s, "DELETE", "/api/v1/session", "", testOrigin, cookie, csrf); ended.Code != http.StatusOK {
		t.Fatalf("existing session logout failed: %d", ended.Code)
	}
	if got := request(s, "POST", endpoint, string(payload), testOrigin, jobCookie, csrf); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session could still access jobs: %d", got.Code)
	}
}
