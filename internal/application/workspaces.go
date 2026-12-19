package application

import (
	"context"
	"warigari/internal/adapters/storage"
)

func dispatchWorkspaceChange(ctx context.Context, request Request, store *storage.Store, digest string) Result {
	change := storage.Change{Command: request.Command, WorkspaceID: request.WorkspaceID, RequestID: request.RequestID, RequestDigest: digest, Arguments: request.Arguments}
	if request.Mode != "execute" {
		plan, err := store.Prepare(ctx, change, request.Mode == "plan")
		if err != nil {
			return failResult(request.RequestID, err)
		}
		result := Success(request.RequestID, planData(plan, request.Mode == "plan"))
		result.Status = "planned"
		return result
	}
	receipt, err := store.Execute(ctx, change)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, map[string]any{"receipt": receipt, "projectFilesChanged": receipt.ProjectFilesChanged})
}

func (s *Service) InspectWorkspaceFolder(ctx context.Context, workspace, path string) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	folder, err := store.InspectWorkspaceFolder(ctx, workspace, path)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, folder)
}

func (s *Service) CreateWorkspaceFolder(ctx context.Context, workspace, parent, name string) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	folder, err := store.CreateWorkspaceFolder(ctx, workspace, parent, name)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, folder)
}

func planData(plan storage.WorkspacePlan, persisted bool) map[string]any {
	w, local := plan.Draft.Find(plan.Plan.WorkspaceID)
	name, root := "", ""
	if w != nil {
		name = w.Name
	}
	if local != nil {
		root = local.Root
	}
	willChange := plan.File != nil && len(plan.File.Steps) > 0
	return map[string]any{"plan": plan.Plan, "persisted": persisted, "command": plan.Command, "arguments": plan.Arguments, "name": name, "root": root, "projectFilesChanged": false, "willChangeProjectFiles": willChange, "resultingPaths": storage.RegistrationPaths(plan)}
}
