package application

import (
	"context"
	"encoding/json"
	"warigari/internal/adapters/storage"
)

func gitPlanData(p storage.GitPlan, persisted bool) map[string]any {
	return map[string]any{"plan": p.Plan, "command": p.Command, "arguments": p.Arguments, "targets": p.Targets, "persisted": persisted, "projectFilesChanged": false, "willChangeProjectFiles": p.Command == "repo.clone" || p.Command == "repo.pull"}
}
func gitResult(id string, b storage.GitBatch) Result {
	r := Success(id, b)
	r.Status = b.State
	if b.State == "running" {
		r.Status = "interrupted"
	}
	r.OK = b.State == "succeeded"
	if !r.OK {
		code, message := "GIT_FAILED", "One or more selected Git operations did not succeed. Inspect the item outcomes."
		if b.State == "partially-succeeded" {
			code = "PARTIAL_FAILURE"
		}
		if b.State == "cancelled" {
			code = "CANCELLED"
		}
		if b.State == "running" || b.State == "interrupted" {
			code = "INTERRUPTED"
		}
		for _, item := range b.Items {
			if item.Error != nil && b.State == "failed" {
				code = item.Error.Code
				break
			}
		}
		r.Errors = []Problem{{code, message}}
	}
	return r
}
func (s *Service) dispatchGit(ctx context.Context, request Request, store *storage.Store, digest string) (Result, bool) {
	str := func(k string) string { v, _ := request.Arguments[k].(string); return v }
	ids := func() []string {
		raw, _ := json.Marshal(request.Arguments["repositoryIds"])
		var result []string
		_ = json.Unmarshal(raw, &result)
		return result
	}
	switch request.Command {
	case "auth.status", "auth.login", "auth.select", "github.list", "github.create":
		data, e := store.GitHub(ctx, request.Command, request.Arguments, request.Mode == "execute", request.RequestID, digest)
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		r := Success(request.RequestID, data)
		if request.Mode != "execute" {
			r.Status = "planned"
		}
		return r, true
	case "repo.status":
		all, _ := request.Arguments["all"].(bool)
		cached, _ := request.Arguments["cached"].(bool)
		data, e := store.GitStatus(ctx, request.WorkspaceID, ids(), all, cached)
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		return Success(request.RequestID, data), true
	case "repo.clone", "repo.fetch", "repo.pull", "repo.push":
		if request.Mode == "execute" {
			batches, e := store.GitOperations(ctx, "", "list")
			if e != nil {
				return failResult(request.RequestID, e), true
			}
			for _, b := range batches {
				if b.RequestID == request.RequestID {
					if b.Digest != digest {
						return Failure(request.RequestID, "REQUEST_ID_REUSED", "This request ID belongs to another Git execution."), true
					}
					return gitResult(request.RequestID, b), true
				}
			}
		}
		p, e := store.GitPrepare(ctx, storage.Change{Command: request.Command, WorkspaceID: request.WorkspaceID, RequestID: request.RequestID, RequestDigest: digest, Arguments: request.Arguments}, request.Mode != "dry-run")
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		if request.Mode != "execute" {
			r := Success(request.RequestID, gitPlanData(p, request.Mode == "plan"))
			r.Status = "planned"
			return r, true
		}
		b, e := store.GitApply(ctx, p, request.RequestID, digest)
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		return gitResult(request.RequestID, b), true
	case "operation.retry":
		p, e := store.GitRetry(ctx, str("operationId"), ids(), request.RequestID, digest, request.Mode != "dry-run")
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		r := Success(request.RequestID, gitPlanData(p, request.Mode != "dry-run"))
		r.Status = "planned"
		return r, true
	case "plan.show", "plan.apply", "plan.cancel":
		p, e := store.GitPlan(ctx, str("planId"))
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		if p == nil {
			return Result{}, false
		}
		if request.WorkspaceID != "" && request.WorkspaceID != p.Plan.WorkspaceID {
			return Failure(request.RequestID, "PLAN_BLOCKED", "This plan belongs to another workspace."), true
		}
		if request.Command == "plan.show" {
			return Success(request.RequestID, gitPlanData(*p, true)), true
		}
		if request.Command == "plan.cancel" {
			e = store.GitCancelPlan(ctx, p.Plan.ID)
			if e != nil {
				return failResult(request.RequestID, e), true
			}
			return Success(request.RequestID, map[string]any{"cancelled": true}), true
		}
		b, e := store.GitApply(ctx, *p, request.RequestID, digest)
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		return gitResult(request.RequestID, b), true
	case "operation.show", "operation.cancel", "operation.resume":
		batches, e := store.GitOperations(ctx, str("operationId"), "show")
		if e != nil {
			return failResult(request.RequestID, e), true
		}
		if len(batches) == 0 {
			return Result{}, false
		}
		if request.Command == "operation.resume" {
			return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Git outcomes are not replayed automatically. Stop the old operation, inspect status, and plan operation retry with explicit failed item IDs."), true
		}
		if request.Command == "operation.cancel" {
			batches, e = store.GitOperations(ctx, str("operationId"), "cancel")
			if e != nil {
				return failResult(request.RequestID, e), true
			}
		}
		return Success(request.RequestID, batches[0]), true
	}
	return Result{}, false
}
