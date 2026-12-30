package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func dispatchRestoreProfile(ctx context.Context, request Request, store *storage.Store) Result {
	arg := func(name string) string {
		value, _ := request.Arguments[name].(string)
		return value
	}
	id, profile := request.RequestID, arg("profileId")
	switch request.Command {
	case "session.list":
		sessions, err := store.Sessions(ctx)
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, map[string]any{"sessions": sessions})
	case "session.save":
		expected := arg("review")
		if (request.Mode == "execute") != (expected != "") {
			return Failure(id, "USER_SELECTION_REQUIRED", "Preview the session and confirm the exact review.")
		}
		ids, transport := handoffArguments(request)
		edit, err := store.SaveSessionBatch(ctx, request.WorkspaceID, arg("name"), profile, expected, transport, ids, arg("batchId"))
		if err != nil {
			return failResult(id, err)
		}
		result := Success(id, edit)
		if !edit.Applied {
			result.Status = "planned"
		}
		return result
	case "profile.list":
		list, err := store.RestoreProfiles(ctx)
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, list)
	case "profile.progress":
		var run storage.RestoreProfileRun
		var err error
		if profile != "" {
			run, err = store.LatestRestoreProfileRun(ctx, profile)
		} else {
			run, err = store.RestoreProfileRun(ctx, arg("jobId"))
		}
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, run)
	case "profile.review":
		review, err := store.ReviewRestoreProfile(ctx, profile)
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, review)
	case "profile.restore-overview":
		var review storage.RestoreOverview
		var err error
		if compare, _ := request.Arguments["compare"].(bool); compare {
			var snapshot *storage.SessionSnapshot
			if input, ok := request.Arguments["snapshot"]; ok {
				raw, e := json.Marshal(input)
				if e != nil || json.Unmarshal(raw, &snapshot) != nil {
					return Failure(id, "INVALID_ARGUMENT", "Select a valid session comparison file.")
				}
			}
			review, err = store.CompareSession(ctx, profile, arg("profileRevision"), arg("setupId"), snapshot)
		} else {
			if arg("profileRevision") != "" || arg("setupId") != "" || request.Arguments["snapshot"] != nil {
				return Failure(id, "INVALID_ARGUMENT", "Use compare for handoff evidence.")
			}
			review, err = store.ReviewProfileOverview(ctx, profile)
		}
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, review)
	case "profile.apply":
		var opts struct {
			NetworkLimit int `json:"networkLimit"`
		}
		raw, _ := json.Marshal(request.Arguments)
		if json.Unmarshal(raw, &opts) != nil {
			return Failure(id, "INVALID_ARGUMENT", "Choose a network limit from 1 to 8.")
		}
		run, err := store.RunRestoreProfileWithLimit(ctx, profile, arg("review"), opts.NetworkLimit)
		if err != nil {
			result := failResult(id, err)
			if run.JobID != "" {
				result.Data = run
			}
			return result
		}
		complete := 0
		for _, item := range run.Items {
			if item.State == "succeeded" || item.State == "reused" {
				complete++
			}
		}
		if complete == len(run.Items) {
			return Success(id, run)
		}
		result := Failure(id, "PLAN_BLOCKED", "Review the incomplete restore placements.")
		if complete > 0 {
			result.Status = "partially-succeeded"
			result.Errors[0].Code = "PARTIAL_FAILURE"
		} else {
			for _, item := range run.Items {
				if item.State == "interrupted" {
					result.Status, result.Errors[0].Code = "interrupted", "INTERRUPTED"
					break
				}
			}
		}
		result.Data = run
		return result
	case "profile.save":
		expected, rollback := arg("review"), arg("rollback")
		if (request.Mode == "execute") != (expected != "") {
			return Failure(id, "USER_SELECTION_REQUIRED", "Preview the profile change, then confirm that exact review.")
		}
		appendPins, _ := request.Arguments["append"].(bool)
		inputs := 0
		for _, field := range []string{"entries", "manifest", "bundle", "savedSelection", "rollback"} {
			if _, ok := request.Arguments[field]; ok {
				inputs++
			}
		}
		if inputs != 1 || (rollback == "" && arg("name") == "") || (rollback != "" && appendPins) {
			return Failure(id, "INVALID_ARGUMENT", "Choose one profile input and a name, or select a revision to roll back to.")
		}
		var pins []domain.RestoreProfileEntry
		if raw, exists := request.Arguments["entries"]; exists {
			data, _ := json.Marshal(raw)
			if err := json.Unmarshal(data, &pins); err != nil {
				return Failure(id, "SCHEMA_INVALID", "Choose valid restore profile placements.")
			}
		} else if rollback == "" {
			var manifest, bundle json.RawMessage
			if value, ok := request.Arguments["manifest"]; ok {
				manifest, _ = json.Marshal(value)
			}
			if value, ok := request.Arguments["bundle"]; ok {
				bundle, _ = json.Marshal(value)
			}
			saved, _ := request.Arguments["savedSelection"].(bool)
			var err error
			pins, err = store.RestoreProfilePins(ctx, arg("workspace"), manifest, bundle, saved)
			if err != nil {
				return failResult(id, err)
			}
		}
		edit, err := store.EditRestoreProfile(ctx, profile, arg("name"), rollback, expected, pins, appendPins)
		if err != nil {
			return failResult(id, err)
		}
		result := Success(id, edit)
		if !edit.Applied {
			result.Status = "planned"
		}
		return result
	}
	return Failure(id, "UNKNOWN_COMMAND", "Unknown restore profile command.")
}
