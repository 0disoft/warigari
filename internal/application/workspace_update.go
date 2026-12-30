package application

import (
	"context"
	"encoding/json"
	"time"
	"warigari"
	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
)

type WorkspaceUpdateResult struct {
	storage.WorkspaceUpdate
	Running  string  `json:"runningVersion"`
	Latest   *string `json:"latestVersion,omitempty"`
	AppState string  `json:"appState"`
}

func (s *Service) workspaceUpdate(ctx context.Context, r Request, store *storage.Store) Result {
	ctx = updateContext(ctx)
	action, _ := r.Arguments["action"].(string)
	id, _ := r.Arguments["planId"].(string)
	if (action == "apply" || action == "report" || action == "retry-failed" || action == "replan-remaining") != (id != "") {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Supply a workspace update plan ID only for apply, report, retry-failed or replan-remaining.")
	}
	if _, specified := r.Arguments["concurrency"]; specified && action != "check" && action != "plan" {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Choose concurrency when checking or planning. Apply uses the saved plan.")
	}
	out := WorkspaceUpdateResult{Running: warigari.Version(), AppState: "unchecked"}
	var err error
	switch action {
	case "check", "plan":
		check, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		// Release lookup is independent of catalog and checkout inspection.
		release := make(chan Result, 1)
		go func() { release <- s.UpdateStatus(check, r.RequestID) }()
		concurrency := 4
		switch n := r.Arguments["concurrency"].(type) {
		case int:
			concurrency = n
		case float64:
			concurrency = int(n)
		}
		out.WorkspaceUpdate, err = store.PrepareWorkspaceUpdateWithConcurrency(ctx, r.WorkspaceID, action == "plan", concurrency)
		if err != nil {
			cancel()
		}
		status := <-release
		out.AppState = "unavailable"
		if app, ok := status.Data.(updates.Status); ok {
			out.AppState, out.Latest = app.State, app.Latest
		}
	case "latest":
		out.WorkspaceUpdate, err = store.LatestWorkspaceUpdate(ctx, r.WorkspaceID)
	case "replan-remaining":
		out.WorkspaceUpdate, err = store.ReplanRemaining(ctx, r.WorkspaceID, id)
	case "retry-failed":
		out.WorkspaceUpdate, err = store.RetryFailedUpdate(ctx, r.WorkspaceID, id)
	case "report", "apply":
		out.WorkspaceUpdate, err = store.WorkspaceUpdateResult(ctx, r.WorkspaceID, id, action == "apply")
	default:
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Select check, plan, apply, report, latest, retry-failed or replan-remaining.")
	}
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, out)
}

// Only saved reports are pageable. Check, plan, retry and apply keep their
// original contracts and never accept a filtered list as an approval.
func (s *Service) workspaceUpdatePage(ctx context.Context, r Request, store *storage.Store) Result {
	var q storage.UpdatePageQuery
	data, err := json.Marshal(r.Arguments)
	if err != nil || json.Unmarshal(data, &q) != nil {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Invalid update page query.")
	}
	page, err := store.WorkspaceUpdatePage(updateContext(ctx), r.WorkspaceID, q)
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, struct {
		storage.UpdatePage
		Running  string `json:"runningVersion"`
		AppState string `json:"appState"`
	}{page, warigari.Version(), "unchecked"})
}

type updateProcessKey struct{}

func WithUpdateProcess(ctx context.Context, instance, installed string) context.Context {
	return context.WithValue(ctx, updateProcessKey{}, storage.UpdateRuntime{Process: instance, Installed: installed})
}
func updateContext(ctx context.Context) context.Context {
	rt, _ := ctx.Value(updateProcessKey{}).(storage.UpdateRuntime)
	rt.Running = warigari.Version()
	if rt.Installed == "" {
		rt.Installed = rt.Running
	}
	return storage.WithUpdateRuntime(ctx, rt)
}

func (s *Service) workspaceUpdateFlow(ctx context.Context, r Request, store *storage.Store) Result {
	ctx = updateContext(ctx)
	a := r.Arguments
	action, _ := a["action"].(string)
	plan, _ := a["planId"].(string)
	id, _ := a["intentId"].(string)
	review, _ := a["review"].(string)
	_, hasLimit := a["concurrency"]
	fetch, hasFetch := a["fetch"].(bool)
	if (action == "report") != (plan != "") || (action == "resume") != (id != "") || (action == "resume") != (review != "") || (action != "start" && (hasLimit || hasFetch)) {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Select a saved report or resume one explicitly reviewed update.")
	}
	includeReview, _ := a["includeReview"].(bool)
	var flow storage.UpdateFlow
	var err error
	switch action {
	case "start":
		n := 4
		switch value := a["concurrency"].(type) {
		case int:
			n = value
		case float64:
			n = int(value)
		}
		flow, err = store.StartUpdate(ctx, r.WorkspaceID, fetch, n)
	case "resume":
		flow, err = store.ResumeUpdate(ctx, r.WorkspaceID, id, review)
	default:
		if includeReview {
			flow, err = store.ReviewUpdate(ctx, r.WorkspaceID, plan)
		} else {
			flow, err = store.UpdateFlow(ctx, r.WorkspaceID, plan)
		}
	}
	if err != nil {
		return failResult(r.RequestID, err)
	}
	if !includeReview {
		flow.Details = nil
	}
	if include, _ := a["includeCoverage"].(bool); !include {
		flow.Coverage = nil
	}
	if compact, _ := a["compact"].(bool); compact {
		var ids []string
		raw, _ := json.Marshal(a["repositoryIds"])
		_ = json.Unmarshal(raw, &ids)
		flow.Compact(ids)
	}
	return Success(r.RequestID, flow)
}
