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
	if (action == "apply" || action == "report") != (id != "") {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Supply a workspace update plan ID only for apply or report.")
	}
	out := WorkspaceUpdateResult{Running: warigari.Version(), AppState: "unchecked"}
	var err error
	switch action {
	case "check", "plan":
		check, cancel := context.WithTimeout(ctx, 8*time.Second)
		status := s.UpdateStatus(check, r.RequestID)
		cancel()
		out.AppState = "unavailable"
		if app, ok := status.Data.(updates.Status); ok {
			out.AppState, out.Latest = app.State, app.Latest
		}
		out.WorkspaceUpdate, err = store.PrepareWorkspaceUpdate(ctx, r.WorkspaceID, action == "plan")
	case "report", "apply":
		out.WorkspaceUpdate, err = store.WorkspaceUpdateResult(ctx, r.WorkspaceID, id, action == "apply")
	default:
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Select check, plan, apply or report.")
	}
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, out)
}
