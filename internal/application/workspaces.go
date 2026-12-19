package application

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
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
	directory := s.resolveDataDirectory().path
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
		review, _ := request.Arguments["review"].(string)
		if (request.Mode == "execute") != (review != "") {
			return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the catalog migration and supply its review digest to apply it.")
		}
		migration, err := store.MigrateLocalCatalog(ctx, review)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		result := Success(request.RequestID, migration)
		if request.Mode == "plan" {
			result.Status = "planned"
		}
		return result
	case "catalog.source":
		review, _ := request.Arguments["review"].(string)
		if (request.Mode == "execute") != (review != "") {
			return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview the repository source and supply its review digest to apply it.")
		}
		readRemote := func(field string) *domain.ProjectRemote {
			remote, ok := request.Arguments[field].(map[string]any)
			if !ok {
				return nil
			}
			provider, _ := remote["provider"].(string)
			project, _ := remote["project"].(string)
			return &domain.ProjectRemote{Provider: provider, Project: project}
		}
		placement, _ := request.Arguments["placementId"].(string)
		share, _ := request.Arguments["shareFrom"].(string)
		change, err := store.ChangeCatalogSource(ctx, request.WorkspaceID, placement, share, readRemote("origin"), readRemote("upstream"), review)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		result := Success(request.RequestID, change)
		if request.Mode == "plan" {
			result.Status = "planned"
		}
		return result
	case "workspace.restore-manifest", "workspace.restore-pinned", "workspace.restore-capture":
		return restoreManifestRequest(ctx, request, store)
	case "workspace.restore-progress":
		revision, _ := request.Arguments["selectionRevision"].(string)
		progress, err := store.RestoreProgress(ctx, request.WorkspaceID, revision)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, progress)
	case "workspace.restore-outcome":
		planID, _ := request.Arguments["planId"].(string)
		outcome, err := store.RestoreOutcome(ctx, request.WorkspaceID, planID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, outcome)
	case "workspace.restore-apply":
		planID, _ := request.Arguments["planId"].(string)
		revision, _ := request.Arguments["selectionRevision"].(string)
		if err := store.RecordRestoreApproval(ctx, request.WorkspaceID, revision, planID); err != nil {
			return failResult(request.RequestID, err)
		}
		request.Command = "plan.apply"
		request.Arguments = map[string]any{"planId": planID}
		return dispatchPlan(ctx, request, store, digest)
	case "repo.gitlab", "repo.set-gitlab":
		return repositoryGitLab(ctx, request, store)
	case "environment.save", "environment.show", "environment.inventory", "environment.inspect", "environment.verify", "environment.plan", "environment.apply":
		return s.environment(ctx, request, store)
	case "workspace.update":
		return s.workspaceUpdate(ctx, request, store)
	case "workspace.health":
		return s.workspaceHealth(ctx, request, store)
	case "workspace.activity":
		rows, err := store.ProjectActivity(ctx, request.WorkspaceID)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, map[string]any{"projects": rows})
	case "workspace.handoff-check":
		ids, transport := handoffArguments(request)
		report, err := store.CheckHandoff(ctx, request.WorkspaceID, ids, transport)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, report)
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
	}
	if result, handled := s.dispatchSync(ctx, request, store, digest); handled {
		return result
	}
	if result, handled := s.dispatchGit(ctx, request, store, digest); handled {
		return result
	}
	getString := func(key string) string { value, _ := request.Arguments[key].(string); return value }
	switch request.Command {
	case "workspace.project-tree":
		var query storage.ProjectTreeQuery
		raw, _ := json.Marshal(request.Arguments)
		if err := json.Unmarshal(raw, &query); err != nil {
			return Failure(request.RequestID, "INVALID_ARGUMENT", "Invalid project tree query.")
		}
		data, err := store.ProjectTree(ctx, request.WorkspaceID, query)
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, data)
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
		report, err := store.Scan(ctx, request.WorkspaceID, discovery.Options{RepositoryID: getString("repositoryId"), Exclude: stringsArg("exclude"), IncludeDefaults: stringsArg("includeDefaults"), ExcludeDefaults: stringsArg("excludeDefaults")})
		if err != nil {
			return failResult(request.RequestID, err)
		}
		return Success(request.RequestID, report)
	case "workspace.create", "workspace.select", "workspace.set-root", "workspace.attach", "category.place", "repo.place", "orphan.remove", "scan.register", "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.add", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "repo.remove-checkout", "workspace.remove", "trash.restore":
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

// LargeSelection allows a larger request only for commands with up to 2048 repository IDs.
func LargeSelection(command string) bool {
	return command == "workspace.handoff-check" || command == "setup.plan"
}
