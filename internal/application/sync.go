package application

import (
	"context"
	"encoding/json"
	"strings"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func syncPlanData(p storage.SyncPlan, persisted bool) map[string]any {
	result := map[string]any{"plan": map[string]any{"id": p.ID, "state": p.State, "conflicts": p.Conflicts, "deviceId": p.DeviceID, "catalogRevision": p.Before.CatalogRevision(), "localStateRevision": p.Before.Local.Revision, "targetCatalogRevision": domain.Hash(p.Target.Canonical()), "remoteRevision": p.RemoteHead}, "command": p.Command, "configuration": p.Configuration, "workspaces": p.Target.Workspaces, "persisted": persisted, "projectFilesChanged": false, "physicalPlacementIsSeparate": true}
	if p.Command == "sync.download" {
		result["catalogChanges"], result["catalogDetails"] = domain.CatalogDiff(p.Before.Catalog, p.Target, 100)
	}
	if len(p.GitLabMappings) > 0 {
		result["gitLabMappings"] = p.GitLabMappings
	}
	if p.Arguments["migrateCatalog"] == true {
		result["catalogMigration"] = map[string]any{"from": p.Before.Catalog.Version, "to": p.Target.Version,
			"sharedGitLab": append([]storage.CatalogGitLabEntry{}, p.LegacyGitLab...)}
	}
	return result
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

// AutoDownloadCatalog is used by the local UI process for one scheduled check.
func (s *Service) AutoDownloadCatalog(ctx context.Context) (storage.AutomaticCatalogCheck, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.AutomaticCatalogCheck{}, err
	}
	return store.AutoDownload(ctx)
}

func (s *Service) CatalogAutoUpload(ctx context.Context) (storage.CatalogAutoUpload, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.CatalogAutoUpload{}, err
	}
	return store.CatalogAutoUpload(ctx)
}

func (s *Service) SetCatalogAutoUpload(ctx context.Context, connection string, enabled bool) (storage.CatalogAutoUpload, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.CatalogAutoUpload{}, err
	}
	return store.SetCatalogAutoUpload(ctx, connection, enabled)
}

func (s *Service) AutoUploadCatalog(ctx context.Context, revision string) (storage.AutomaticCatalogCheck, error) {
	store, err := s.stateStore()
	if err != nil {
		return storage.AutomaticCatalogCheck{}, err
	}
	return store.AutoUpload(ctx, revision)
}

type syncTransferRow struct {
	ID         string               `json:"id"`
	Command    string               `json:"command"`
	State      string               `json:"state"`
	Accepted   bool                 `json:"metadataAccepted"`
	Commit     string               `json:"commit"`
	Started    string               `json:"startedAt"`
	Finished   *string              `json:"finishedAt"`
	Trigger    string               `json:"trigger"`
	Repository domain.GitHub        `json:"repository"`
	Error      *domain.Diagnostic   `json:"error"`
	Recovery   storage.SyncRecovery `json:"recovery"`
}

func (s *Service) SyncTransferHistory(ctx context.Context) Result {
	id := ID("req")
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	operations, err := store.SyncTransfers(ctx, "")
	if err != nil {
		return failResult(id, err)
	}
	rows := make([]syncTransferRow, 0, len(operations))
	for _, transfer := range operations {
		op := transfer.Operation
		commit := op.Commit
		if commit == "" && op.Accepted {
			commit = op.Plan.RemoteHead
		}
		rows = append(rows, syncTransferRow{
			ID: op.ID, Command: op.Plan.Command, State: op.State, Accepted: op.Accepted, Commit: commit,
			Started: op.Started, Finished: op.Finished, Trigger: op.Trigger(),
			Repository: op.Plan.Configuration.Repository, Error: op.Error, Recovery: transfer.Recovery,
		})
	}
	return Success(id, rows)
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
	case "sync.placements":
		var query storage.SyncPlacementQuery
		raw, _ := json.Marshal(r.Arguments)
		if err := json.Unmarshal(raw, &query); err != nil {
			return Failure(r.RequestID, "INVALID_ARGUMENT", "Invalid placement query."), true
		}
		data, err := store.SyncPlacements(ctx, query)
		if err != nil {
			return failResult(r.RequestID, err), true
		}
		return Success(r.RequestID, data), true
	case "sync.recovery":
		transfers, err := store.SyncTransfers(ctx, get("operationId"))
		if err != nil {
			return failResult(r.RequestID, err), true
		}
		if len(transfers) != 1 {
			return Failure(r.RequestID, "RESOURCE_NOT_FOUND", "The catalog operation was not found."), true
		}
		transfer := transfers[0]
		return Success(r.RequestID, map[string]any{"operationId": transfer.Operation.ID, "state": transfer.Operation.State,
			"commitIntent": transfer.Operation.Commit, "error": transfer.Operation.Error, "recovery": transfer.Recovery}), true
	case "sync.status":
		data, e := store.SyncStatus(ctx)
		if e != nil {
			return failResult(r.RequestID, e), true
		}
		data["automaticSync"] = s.AutoSyncEnabled && data["connected"] == true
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
		if r.Mode == "execute" && r.Arguments["migrateCatalog"] == true {
			return Failure(r.RequestID, "USER_SELECTION_REQUIRED", "Save a migration plan and explicitly submit the reviewed plan ID."), true
		}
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
	}
	return Result{}, false
}
