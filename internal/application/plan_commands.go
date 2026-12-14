package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func dispatchPlan(ctx context.Context, request Request, store *storage.Store, digest string) Result {
	planID, _ := request.Arguments["planId"].(string)
	// Preserve journal precedence and surface unreadable journals before falling back.
	if request.Command != "plan.list" {
		p, e := store.SyncPlan(ctx, planID)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		if p != nil {
			if request.WorkspaceID != "" {
				return Failure(request.RequestID, "PLAN_BLOCKED", "Catalog synchronization is global; omit workspace selection.")
			}
			if request.Command == "plan.show" {
				return Success(request.RequestID, syncPlanData(*p, true))
			}
			if request.Command == "plan.cancel" {
				if e = store.SyncCancelPlan(ctx, p.ID); e != nil {
					return failResult(request.RequestID, e)
				}
				return Success(request.RequestID, map[string]any{"cancelled": true})
			}
			if request.Command == "plan.resolve" {
				raw, _ := json.Marshal(request.Arguments["resolutions"])
				var choices []map[string]any
				_ = json.Unmarshal(raw, &choices)
				next, e := store.SyncResolve(ctx, p.ID, request.RequestID, digest, choices, request.Mode != "dry-run")
				if e != nil {
					return failResult(request.RequestID, e)
				}
				result := Success(request.RequestID, syncPlanData(next, request.Mode != "dry-run"))
				result.Status = "planned"
				return result
			}
			op, e := store.SyncApply(ctx, *p, request.RequestID, digest)
			if e != nil {
				return failResult(request.RequestID, e)
			}
			return syncResult(request.RequestID, op)
		}
	}
	if request.Command != "plan.list" && request.Command != "plan.resolve" {
		p, e := store.GitPlan(ctx, planID)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		if p != nil {
			if request.WorkspaceID != "" && request.WorkspaceID != p.Plan.WorkspaceID {
				return Failure(request.RequestID, "PLAN_BLOCKED", "This plan belongs to another workspace.")
			}
			if request.Command == "plan.show" {
				return Success(request.RequestID, gitPlanData(*p, true))
			}
			if request.Command == "plan.cancel" {
				e = store.GitCancelPlan(ctx, p.Plan.ID)
				if e != nil {
					return failResult(request.RequestID, e)
				}
				return Success(request.RequestID, map[string]any{"cancelled": true})
			}
			b, e := store.GitApply(ctx, *p, request.RequestID, digest)
			if e != nil {
				return failResult(request.RequestID, e)
			}
			return gitResult(request.RequestID, b)
		}
	}
	switch request.Command {
	case "plan.list", "plan.show":
		plans, err := store.Plans(ctx)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		sort.Slice(plans, func(i, j int) bool {
			return domain.CompareTimestamps(plans[i].Plan.CreatedAt, plans[j].Plan.CreatedAt) > 0
		})
		if request.Command == "plan.show" {
			for _, plan := range plans {
				if plan.Plan.ID == planID {
					if request.WorkspaceID != "" && request.WorkspaceID != plan.Plan.WorkspaceID {
						return Failure(request.RequestID, "PLAN_BLOCKED", "This plan belongs to another workspace.")
					}
					return Success(request.RequestID, planData(plan, true))
				}
			}
			return Failure(request.RequestID, "RESOURCE_NOT_FOUND", "The plan was not found.")
		}
		rows := []any{}
		for _, plan := range plans {
			rows = append(rows, planData(plan, true))
		}
		syncPlans, e := store.SyncPlans(ctx)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		for _, p := range syncPlans {
			rows = append(rows, syncPlanData(p, true))
		}
		gitPlans, e := store.GitPlans(ctx)
		if e != nil {
			return failResult(request.RequestID, e)
		}
		for _, p := range gitPlans {
			rows = append(rows, gitPlanData(p, true))
		}
		return Success(request.RequestID, map[string]any{"plans": rows})
	case "plan.apply":
		receipt, err := store.Apply(ctx, planID, request.RequestID, digest, request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"receipt": receipt, "projectFilesChanged": receipt.ProjectFilesChanged})
	case "plan.cancel":
		if request.Mode != "execute" {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Plan cancellation executes directly and is idempotent.")
		}
		if err := store.Cancel(ctx, planID, request.WorkspaceID); err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"cancelled": true})
	case "plan.resolve":
		raw, _ := json.Marshal(request.Arguments["resolutions"])
		var resolutions []map[string]any
		_ = json.Unmarshal(raw, &resolutions)
		plan, err := store.Resolve(ctx, planID, request.RequestID, digest, resolutions, request.Mode != "dry-run", request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		result := Success(request.RequestID, planData(plan, request.Mode != "dry-run"))
		result.Status = "planned"
		return result
	}
	return Failure(request.RequestID, "UNKNOWN_COMMAND", "Unknown plan command.")
}

func dispatchOperation(ctx context.Context, request Request, store *storage.Store) Result {
	action := strings.TrimPrefix(request.Command, "operation.")
	operationID, _ := request.Arguments["operationId"].(string)
	if action != "list" {
		ops, err := store.SyncOperations(ctx, operationID, action)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		if len(ops) != 0 {
			if action == "resume" {
				return syncResult(request.RequestID, ops[0])
			}
			return Success(request.RequestID, ops[0])
		}
		batches, e := store.GitOperations(ctx, operationID, "show")
		if e != nil {
			return failResult(request.RequestID, e)
		}
		if len(batches) != 0 {
			if request.Command == "operation.resume" {
				if batches[0].Plan.Offline {
					return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Stop any outstanding offline operation, then use transfer resume with the original package.")
				}
				return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Git outcomes are not replayed automatically. Stop the old operation, inspect status, and plan operation retry with explicit failed item IDs.")
			}
			if request.Command == "operation.cancel" {
				batches, e = store.GitOperations(ctx, operationID, "cancel")
				if e != nil {
					return failResult(request.RequestID, e)
				}
			}
			return Success(request.RequestID, batches[0])
		}
	}
	data, err := store.Operate(ctx, operationID, action)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	if request.Command == "operation.list" {
		batches, e := store.GitOperations(ctx, "", "list")
		if e != nil {
			return failResult(request.RequestID, e)
		}
		data["gitOperations"] = batches
		syncOps, e := store.SyncOperations(ctx, "", "list")
		if e != nil {
			return failResult(request.RequestID, e)
		}
		type syncOperationView struct {
			storage.SyncOperation
			Trigger string `json:"trigger"`
		}
		views := make([]syncOperationView, 0, len(syncOps))
		for _, operation := range syncOps {
			views = append(views, syncOperationView{SyncOperation: operation, Trigger: operation.Trigger()})
		}
		data["syncOperations"] = views
	}
	return Success(request.RequestID, data)
}
