package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

// JobRequest is the version 2 intake and observation contract. Its reviewed
// intent is dispatched through the same operation services as the workbench.
type JobRequest struct {
	APIVersion int        `json:"apiVersion"`
	RequestID  string     `json:"requestId"`
	Action     string     `json:"action"`
	JobID      string     `json:"jobId,omitempty"`
	Intent     *JobIntent `json:"intent,omitempty"`
}

type JobIntent struct {
	Command     string         `json:"command"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	Arguments   map[string]any `json:"arguments"`
}

func DecodeJobRequest(raw []byte) (JobRequest, error) {
	var request JobRequest
	validator, err := domain.DefaultValidator()
	if err != nil {
		return request, err
	}
	if _, err = validator.CheckBytes("job-request", raw, nil); err != nil {
		return request, err
	}
	err = json.Unmarshal(raw, &request)
	return request, err
}

func (i JobIntent) execution(jobID string) Request {
	return Request{APIVersion: 1, RequestID: domain.StableID("req", []string{"approved-job", jobID}),
		Command: i.Command, Mode: "execute", WorkspaceID: i.WorkspaceID, Arguments: i.Arguments}
}

func validJobIntent(v *domain.Validator, intent JobIntent, id string) error {
	switch intent.Command {
	case "plan.apply", "workspace.restore-apply", "profile.apply", "setup.apply":
	case "repo.publish":
		review, _ := intent.Arguments["review"].(string)
		if review == "" || intent.Arguments["files"] == nil {
			return domain.Fail("USER_SELECTION_REQUIRED", "Publication requires a reviewed digest and an explicit file selection.")
		}
	default:
		return domain.Fail("INVALID_ARGUMENT", "Select an approved plan, restore group, or first publication.")
	}
	return v.CheckTyped("request", intent.execution(id), nil)
}

func (s *Service) DispatchJob(ctx context.Context, request JobRequest) (result Result) {
	defer func() { result.APIVersion = 2 }()
	id := request.RequestID
	validator, err := domain.DefaultValidator()
	if err != nil {
		return Failure(id, "INTERNAL_ERROR", "Embedded job contracts are unavailable.")
	}
	if err := validator.CheckTyped("job-request", request, nil); err != nil {
		return failResult(id, err)
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	var job storage.ApprovedJob
	switch request.Action {
	case "submit":
		if err := validJobIntent(validator, *request.Intent, id); err != nil {
			return failResult(id, err)
		}
		intent, err := json.Marshal(request.Intent)
		if err != nil {
			return failResult(id, err)
		}
		job, err = store.SubmitApprovedJob(ctx, id, intent)
		if err != nil {
			return failResult(id, err)
		}
		result := Success(id, job)
		if job.State == "queued" || job.State == "running" {
			result.Status = "accepted"
		}
		return result
	case "show":
		job, err = store.ApprovedJob(ctx, request.JobID)
	case "run":
		job, err = store.RunApprovedJob(ctx, request.JobID, func(ctx context.Context, job storage.ApprovedJob) (json.RawMessage, error) {
			var intent JobIntent
			if err := json.Unmarshal(job.Intent, &intent); err != nil {
				return nil, err
			}
			if err := validJobIntent(validator, intent, job.ID); err != nil {
				return nil, err
			}
			return json.Marshal(s.Dispatch(ctx, intent.execution(job.ID)))
		})
	}
	if err != nil {
		return failResult(id, err)
	}
	if request.Action == "run" {
		switch job.State {
		case "completed":
			var outcome Result
			if json.Unmarshal(job.Result, &outcome) != nil {
				return Failure(id, "SCHEMA_INVALID", "The approved job outcome cannot be read.")
			}
			return Result{RequestID: id, OK: outcome.OK, Status: outcome.Status, Data: job, Errors: outcome.Errors}
		case "interrupted":
			return Result{RequestID: id, Status: "interrupted", Data: job, Errors: []Problem{{"INTERRUPTED", "Inspect the underlying operation before approving more work."}}}
		}
	}
	return Success(id, job)
}
