package application

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

type Request struct {
	APIVersion  int            `json:"apiVersion"`
	RequestID   string         `json:"requestId"`
	Command     string         `json:"command"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	Mode        string         `json:"mode"`
	Arguments   map[string]any `json:"arguments"`
}

func (s *Service) stateStore() (*storage.Store, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.Store != nil {
		return s.Store, nil
	}
	locations := s.Doctor()["directories"].(map[string]string)
	directory := locations["data"]
	if directory == "" {
		return nil, domain.Fail("PATH_INVALID", "The application data directory cannot be resolved.")
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		return nil, domain.Fail("INTERNAL_ERROR", "Embedded validation contracts cannot be compiled.")
	}
	store, err := storage.New(directory, v)
	if err != nil {
		return nil, err
	}
	s.Store = store
	return store, nil
}
func failResult(id string, err error) Result {
	var operation *storage.OperationError
	if errors.As(err, &operation) {
		result := Failure(id, operation.Fault.Code, operation.Fault.Message)
		result.Data = map[string]any{"operationId": operation.OperationID, "unapplied": true, "projectFilesMayHaveChanged": operation.Partial}
		if operation.Partial {
			result.Status = "partially-succeeded"
			result.Errors = append([]Problem{{Code: "PARTIAL_FAILURE", Message: "The operation stopped after publishing partial work. Inspect its recorded actual paths before resuming."}}, result.Errors...)
		} else if operation.Fault.Code == "CANCELLED" {
			result.Status = "cancelled"
		}
		return result
	}
	var fault *domain.Fault
	if errors.As(err, &fault) {
		result := Failure(id, fault.Code, fault.Message)
		if fault.Code == "CANCELLED" {
			result.Status = "cancelled"
		}
		return result
	}
	return Failure(id, "IO_FAILED", "The local metadata operation could not complete. Existing data was preserved; inspect storage status before retrying.")
}

func (s *Service) Dispatch(ctx context.Context, request Request) Result {
	responseID := request.RequestID
	if !validRequestID.MatchString(responseID) {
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
	case "update.status":
		return s.UpdateStatus(ctx, request.RequestID)
	case "version", "doctor", "schema":
		return s.Execute(request.RequestID, request.Command)
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(request.RequestID, err)
	}
	digest := domain.Hash(map[string]any{"command": request.Command, "workspaceId": request.WorkspaceID, "mode": request.Mode, "arguments": request.Arguments})
	if result, handled := s.dispatchSync(ctx, request, store, digest); handled {
		return result
	}
	if result, handled := s.dispatchGit(ctx, request, store, digest); handled {
		return result
	}
	getString := func(key string) string { value, _ := request.Arguments[key].(string); return value }
	switch request.Command {
	case "category.list", "repo.list":
		data, err := store.Catalog(ctx, request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, data)
	case "trash.list":
		rows, err := store.Trash(ctx, request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"receipts": rows})
	case "operation.list", "operation.show", "operation.resume", "operation.cancel":
		action := strings.TrimPrefix(request.Command, "operation.")
		data, err := store.Operate(ctx, getString("operationId"), action)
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
			data["syncOperations"] = syncOps
		}
		return Success(request.RequestID, data)
	case "plan.resolve":
		raw, _ := json.Marshal(request.Arguments["resolutions"])
		var resolutions []map[string]any
		_ = json.Unmarshal(raw, &resolutions)
		plan, err := store.Resolve(ctx, getString("planId"), request.RequestID, digest, resolutions, request.Mode != "dry-run", request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		result := Success(request.RequestID, planData(plan, request.Mode != "dry-run"))
		result.Status = "planned"
		return result
	case "workspace.list":
		view, err := store.Load(ctx)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		rows := []map[string]any{}
		var catalogRevision, localRevision, deviceID *string
		if view.Initialized {
			c, l, d := view.Snapshot.CatalogRevision(), view.Snapshot.Local.Revision, view.Snapshot.Local.DeviceID
			catalogRevision = &c
			localRevision = &l
			deviceID = &d
			for _, w := range view.Snapshot.Catalog.Workspaces {
				_, local := view.Snapshot.Find(w.ID)
				root := ""
				bindings := 0
				unapplied := false
				if local != nil {
					root = local.Root
					bindings = len(local.Bindings)
					unapplied = len(w.Categories)+len(w.Repositories) > bindings
					for _, b := range local.Bindings {
						if b.Orphaned || b.AppliedRevision == nil || (local.TargetRevision != nil && *b.AppliedRevision != *local.TargetRevision) {
							unapplied = true
						}
					}
				}
				rows = append(rows, map[string]any{"id": w.ID, "name": w.Name, "root": root, "categoryCount": len(w.Categories), "repositoryCount": len(w.Repositories), "bindingCount": bindings, "hasUnapplied": unapplied})
			}
		}
		return Success(request.RequestID, map[string]any{"initialized": view.Initialized, "activeWorkspaceId": view.Snapshot.Local.ActiveID, "deviceId": deviceID, "catalogRevision": catalogRevision, "localRevision": localRevision, "workspaces": rows})
	case "scan":
		stringsArg := func(key string) []string {
			raw, _ := json.Marshal(request.Arguments[key])
			value := []string{}
			_ = json.Unmarshal(raw, &value)
			return value
		}
		report, err := store.Scan(ctx, request.WorkspaceID, discovery.Options{Exclude: stringsArg("exclude"), IncludeDefaults: stringsArg("includeDefaults"), ExcludeDefaults: stringsArg("excludeDefaults")})
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, report)
	case "workspace.create", "workspace.select", "workspace.set-root", "workspace.attach", "category.place", "repo.place", "orphan.remove", "scan.register", "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.add", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "workspace.remove", "trash.restore":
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
	case "plan.list", "plan.show":
		plans, err := store.Plans(ctx)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		sort.Slice(plans, func(i, j int) bool { return plans[i].Plan.CreatedAt > plans[j].Plan.CreatedAt })
		if request.Command == "plan.show" {
			for _, plan := range plans {
				if plan.Plan.ID == getString("planId") {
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
		receipt, err := store.Apply(ctx, getString("planId"), request.RequestID, digest, request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"receipt": receipt, "projectFilesChanged": receipt.ProjectFilesChanged})
	case "plan.cancel":
		if request.Mode != "execute" {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Plan cancellation executes directly and is idempotent.")
		}
		if err := store.Cancel(ctx, getString("planId")); err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"cancelled": true})
	case "storage.status":
		data, err := store.Status(ctx)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, data)
	case "storage.backups":
		rows, err := store.Backups(ctx)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"backups": rows})
	case "storage.restore":
		var expected *string
		if raw, exists := request.Arguments["expectedCurrentDigest"]; exists {
			if value, ok := raw.(string); ok {
				expected = &value
			}
		} else if request.Mode == "execute" {
			return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview recovery and supply its expectedCurrentDigest before confirming.")
		}
		if request.Mode == "plan" {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Use dry-run for the byte-digest recovery preview.")
		}
		data, err := store.Restore(ctx, getString("backupId"), expected, request.Mode == "execute")
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, data)
	default:
		return s.Execute(request.RequestID, request.Command)
	}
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

// DecodeRequest is shared with the HTTP adapter to reject duplicate JSON members.
func DecodeRequest(data []byte) (Request, error) {
	var request Request
	value, err := domain.Parse(data)
	if err != nil {
		return request, err
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		return request, domain.Fail("INTERNAL_ERROR", "Embedded contracts are unavailable.")
	}
	if err = v.Check("request", value, nil); err != nil {
		return request, err
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return request, domain.Fail("SCHEMA_INVALID", "The request envelope is malformed.")
	}
	return request, nil
}

var validRequestID = regexp.MustCompile(`^req_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
