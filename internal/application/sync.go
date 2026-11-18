package application

import (
	"context"
	"encoding/json"
	"strings"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func syncPlanData(p storage.SyncPlan, persisted bool) map[string]any {
	return map[string]any{"plan": map[string]any{"id": p.ID, "state": p.State, "conflicts": p.Conflicts, "deviceId": p.DeviceID, "catalogRevision": p.Before.CatalogRevision(), "localStateRevision": p.Before.Local.Revision, "targetCatalogRevision": domain.Hash(p.Target.Canonical()), "remoteRevision": p.RemoteHead}, "command": p.Command, "configuration": p.Configuration, "workspaces": p.Target.Workspaces, "persisted": persisted, "projectFilesChanged": false, "physicalPlacementIsSeparate": true}
}
func syncResult(id string, op storage.SyncOperation) Result {
	r := Success(id, op)
	r.OK = op.State == "succeeded"
	r.Status = op.State
	if op.State == "running" {
		r.Status = "interrupted"
	}
	if !r.OK {
		code, message := "INTERRUPTED", "Inspect the catalog transfer before continuing."
		if op.Error != nil {
			code, message = op.Error.Code, op.Error.Message
		}
		r.Errors = []Problem{{code, message}}
	}
	return r
}
func (s *Service) dispatchSync(ctx context.Context, r Request, store *storage.Store, digest string) (Result, bool) {
	if strings.HasPrefix(r.Command, "sync.") && r.WorkspaceID != "" {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Catalog synchronization is global; omit workspace selection."), true
	}
	get := func(key string) string { v, _ := r.Arguments[key].(string); return v }
	if r.Mode == "execute" && (r.Command == "sync.create" || r.Command == "sync.connect" || r.Command == "sync.upload" || r.Command == "sync.download") {
		ops, e := store.SyncOperations(ctx, "", "list")
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		for _, op := range ops {
			if op.RequestID == r.RequestID {
				if op.Digest != digest {
					return Failure(r.RequestID, "REQUEST_ID_REUSED", "This sync request has another body."), true
				}
				return syncResult(r.RequestID, op), true
			}
		}
	}
	switch r.Command {
	case "sync.status":
		data, e := store.SyncStatus(ctx)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		return Success(r.RequestID, data), true
	case "workspace.reconcile":
		data, e := store.Reconcile(ctx, r.WorkspaceID)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		return Success(r.RequestID, data), true
	case "sync.create":
		if r.Mode != "execute" {
			data, e := store.GitHub(ctx, "github.create", r.Arguments, false)
			if e != nil {
				return failResult(r.RequestID, e), true
			}
			if view, ok := data.(map[string]any); ok {
				view["command"] = "sync.create"
				view["physicalPlacementIsSeparate"] = true
			}
			result := Success(r.RequestID, data)
			result.Status = "planned"
			return result, true
		}
		if _, e := store.GitHub(ctx, "github.create", map[string]any{"owner": get("owner"), "name": get("name")}, true, r.RequestID, digest); e != nil {
			return failResult(r.RequestID, e), true
		}
		args := map[string]any{"repository": map[string]any{"host": "github.com", "owner": get("owner"), "name": get("name")}}
		if get("branch") != "" {
			args["branch"] = get("branch")
		}
		if get("transport") != "" {
			args["transport"] = get("transport")
		}
		p, e := store.SyncPrepare(ctx, storage.Change{Command: "sync.connect", RequestID: r.RequestID, RequestDigest: digest, Arguments: args}, true)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		op, e := store.SyncApply(ctx, p, r.RequestID, digest)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		return syncResult(r.RequestID, op), true
	case "sync.connect", "sync.upload", "sync.download":
		p, e := store.SyncPrepare(ctx, storage.Change{Command: r.Command, RequestID: r.RequestID, RequestDigest: digest, Arguments: r.Arguments}, r.Mode != "dry-run")
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		if r.Mode != "execute" {
			result := Success(r.RequestID, syncPlanData(p, r.Mode == "plan"))
			result.Status = "planned"
			return result, true
		}
		op, e := store.SyncApply(ctx, p, r.RequestID, digest)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		return syncResult(r.RequestID, op), true
	case "plan.show", "plan.apply", "plan.cancel", "plan.resolve":
		p, e := store.SyncPlan(ctx, get("planId"))
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		if p == nil {
			return Result{}, false
		}
		if r.WorkspaceID != "" {
			return Failure(r.RequestID, "PLAN_BLOCKED", "Catalog synchronization is global; omit workspace selection."), true
		}
		if r.Command == "plan.show" {
			return Success(r.RequestID, syncPlanData(*p, true)), true
		}
		if r.Command == "plan.cancel" {
			if e = store.SyncCancelPlan(ctx, p.ID); e != nil {
				return failResult(r.RequestID, e), true
			}
			return Success(r.RequestID, map[string]any{"cancelled": true}), true
		}
		if r.Command == "plan.resolve" {
			raw, _ := json.Marshal(r.Arguments["resolutions"])
			var choices []map[string]any
			_ = json.Unmarshal(raw, &choices)
			next, e := store.SyncResolve(ctx, p.ID, r.RequestID, digest, choices, r.Mode != "dry-run")
			if e != nil {
				return failResult(r.RequestID, e), true
			}
			result := Success(r.RequestID, syncPlanData(next, r.Mode != "dry-run"))
			result.Status = "planned"
			return result, true
		}
		op, e := store.SyncApply(ctx, *p, r.RequestID, digest)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		return syncResult(r.RequestID, op), true
	case "operation.show", "operation.resume", "operation.cancel":
		action := "show"
		if r.Command == "operation.resume" {
			action = "resume"
		}
		if r.Command == "operation.cancel" {
			action = "cancel"
		}
		ops, e := store.SyncOperations(ctx, get("operationId"), action)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		if len(ops) == 0 {
			return Result{}, false
		}
		if r.Command == "operation.resume" {
			return syncResult(r.RequestID, ops[0]), true
		}
		return Success(r.RequestID, ops[0]), true
	}
	return Result{}, false
}
