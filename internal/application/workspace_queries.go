package application

import (
	"context"
	"encoding/json"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/storage"
)

func projectTreeRequest(ctx context.Context, request Request, store *storage.Store) Result {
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
}

func listWorkspaces(ctx context.Context, request Request, store *storage.Store) Result {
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
}

func scanWorkspace(ctx context.Context, request Request, store *storage.Store) Result {
	stringsArg := func(key string) []string {
		raw, _ := json.Marshal(request.Arguments[key])
		value := []string{}
		_ = json.Unmarshal(raw, &value)
		return value
	}
	repositoryID, _ := request.Arguments["repositoryId"].(string)
	report, err := store.Scan(ctx, request.WorkspaceID, discovery.Options{RepositoryID: repositoryID, Exclude: stringsArg("exclude"), IncludeDefaults: stringsArg("includeDefaults"), ExcludeDefaults: stringsArg("excludeDefaults")})
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, report)
}

func projectActivity(ctx context.Context, request Request, store *storage.Store) Result {
	rows, err := store.ProjectActivity(ctx, request.WorkspaceID)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, map[string]any{"projects": rows})
}

func checkHandoff(ctx context.Context, request Request, store *storage.Store) Result {
	ids, transport := handoffArguments(request)
	check := store.CheckHandoff
	if include, _ := request.Arguments["includeGroups"].(bool); include {
		check = store.GroupedHandoff
	}
	report, err := check(ctx, request.WorkspaceID, ids, transport)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, report)
}

func readCatalog(ctx context.Context, request Request, store *storage.Store) Result {
	data, err := store.Catalog(ctx, request.WorkspaceID)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, data)
}

func listTrash(ctx context.Context, request Request, store *storage.Store) Result {
	read := store.Trash
	if request.Command == "trash.inspect" {
		read = store.InspectTrash
	}
	rows, err := read(ctx, request.WorkspaceID)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, map[string]any{"receipts": rows})
}
