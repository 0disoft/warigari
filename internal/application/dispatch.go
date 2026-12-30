package application

import (
	"context"
	"warigari/internal/domain"
)

func (s *Service) Dispatch(ctx context.Context, request Request) Result {
	responseID := request.RequestID
	if !ValidRequestID(responseID) {
		responseID = ID("req")
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		return Failure(responseID, "INTERNAL_ERROR", "Embedded contracts are unavailable.")
	}
	if err = v.CheckTyped("request", request, nil); err != nil {
		return failResult(responseID, err)
	}
	switch request.Command {
	case "workspace.restore-review", "workspace.restore-next", "workspace.restore-overview":
		return s.dispatchRestoreReview(ctx, request)
	case "update.status":
		return s.UpdateStatus(ctx, request.RequestID)
	case "ui.check-history":
		return s.CheckHistory(ctx, request.RequestID)
	case "version", "doctor", "schema":
		return s.Execute(request.RequestID, request.Command)
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(request.RequestID, err)
	}
	digest := domain.Hash(map[string]any{"command": request.Command, "workspaceId": request.WorkspaceID, "mode": request.Mode, "arguments": request.Arguments})
	switch request.Command {
	case "setup.inspect", "setup.plan", "setup.resume", "setup.progress", "setup.verify", "setup.cancel", "setup.apply":
		return s.dispatchSetup(ctx, request, store)
	case "session.list", "session.save", "profile.list", "profile.save", "profile.review", "profile.restore-overview", "profile.apply", "profile.progress":
		return dispatchRestoreProfile(ctx, request, store)
	case "catalog.migrate":
		return migrateCatalog(ctx, request, store)
	case "catalog.source":
		return changeCatalogSource(ctx, request, store)
	case "workspace.restore-manifest", "workspace.restore-pinned", "workspace.restore-capture":
		return restoreManifestRequest(ctx, request, store)
	case "workspace.restore-progress":
		return restoreProgressRequest(ctx, request, store)
	case "workspace.restore-outcome":
		return restoreOutcomeRequest(ctx, request, store)
	case "workspace.restore-apply":
		return applyRestoreRequest(ctx, request, store, digest)
	case "repo.gitlab", "repo.set-gitlab":
		return repositoryGitLab(ctx, request, store)
	case "environment.save", "environment.show", "environment.inventory", "environment.inspect", "environment.verify", "environment.plan", "environment.apply":
		return s.environment(ctx, request, store)
	case "workspace.update-flow":
		return s.workspaceUpdateFlow(ctx, request, store)
	case "workspace.update-page":
		return s.workspaceUpdatePage(ctx, request, store)
	case "workspace.update":
		return s.workspaceUpdate(ctx, request, store)
	case "workspace.update-scope":
		result, e := store.WorkspaceUpdateScope(ctx, request.WorkspaceID)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		return Success(request.RequestID, result)
	case "workspace.exclusions":
		result, e := store.Exclusions(ctx)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		return Success(request.RequestID, result)
	case "workspace.exclude":
		args := request.Arguments
		result, e := store.SetExclusion(ctx, request.WorkspaceID, args["repositoryId"].(string), args["expectedRevision"].(string), args["excluded"].(bool))
		if e != nil {
			return failResult(request.RequestID, e)
		}
		return Success(request.RequestID, result)
	case "workspace.health":
		return s.workspaceHealth(ctx, request, store)
	case "workspace.activity":
		return projectActivity(ctx, request, store)
	case "workspace.handoff-check":
		return checkHandoff(ctx, request, store)
	case "workspace.rehearse":
		return s.workspaceRehearsal(ctx, request, store)
	case "workspace.readiness":
		return s.workspaceReadiness(ctx, request, store)
	case "workspace.remote-access":
		return workspaceRemoteAccess(ctx, request, store)
	case "workspace.repos-export", "workspace.repos-import":
		return reposRequest(ctx, request, store)
	case "workspace.gitlab-export", "workspace.gitlab-import":
		return dispatchGitLabTransfer(ctx, request, store)
	case "repo.publish":
		return dispatchPublish(ctx, request, store)
	case "plan.list", "plan.show", "plan.apply", "plan.cancel", "plan.resolve":
		return dispatchPlan(ctx, request, store, digest)
	case "operation.list", "operation.show", "operation.resume", "operation.cancel":
		return dispatchOperation(ctx, request, store)
	case "operation.history":
		return operationHistory(ctx, request, store)
	case "workspace.project-tree":
		return projectTreeRequest(ctx, request, store)
	case "category.list", "repo.list":
		return readCatalog(ctx, request, store)
	case "trash.list", "trash.inspect":
		return listTrash(ctx, request, store)
	case "workspace.list":
		return listWorkspaces(ctx, request, store)
	case "scan":
		return scanWorkspace(ctx, request, store)
	case "workspace.create", "workspace.select", "workspace.set-root", "workspace.attach", "category.place", "repo.place", "orphan.remove", "scan.register", "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.add", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "repo.remove-checkout", "workspace.remove", "trash.restore", "trash.purge":
		return dispatchWorkspaceChange(ctx, request, store, digest)
	case "storage.status":
		return storageStatus(ctx, request, store)
	case "storage.backups":
		return listBackups(ctx, request, store)
	case "storage.restore":
		return restoreStorage(ctx, request, store)
	}
	if result, handled := s.dispatchSync(ctx, request, store, digest); handled {
		return result
	}
	if result, handled := s.dispatchGit(ctx, request, store, digest); handled {
		return result
	}
	return s.Execute(request.RequestID, request.Command)
}
