package application

import (
	"context"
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
	action, _ := r.Arguments["action"].(string)
	id, _ := r.Arguments["planId"].(string)
	if (action == "apply" || action == "report" || action == "retry-failed") != (id != "") {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Supply a workspace update plan ID only for apply, report or retry-failed.")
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
	case "retry-failed":
		out.WorkspaceUpdate, err = store.RetryFailedUpdate(ctx, r.WorkspaceID, id)
	case "report", "apply":
		out.WorkspaceUpdate, err = store.WorkspaceUpdateResult(ctx, r.WorkspaceID, id, action == "apply")
	default:
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Select check, plan, apply, report, latest or retry-failed.")
	}
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, out)
}
