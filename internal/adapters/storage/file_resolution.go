package storage

import (
	"context"
	"encoding/json"
	"os"

	"warigari/internal/domain"
)

func (s *Store) Resolve(ctx context.Context, planID, requestID, digest string, resolutions []map[string]any, persist bool, workspaceIDs ...string) (WorkspacePlan, error) {
	var result WorkspacePlan
	err := s.locked(ctx, persist, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		plans, err := s.plans(root)
		if err != nil {
			return err
		}
		for _, plan := range plans {
			if plan.RequestID == requestID {
				if len(workspaceIDs) > 0 && workspaceIDs[0] != "" && workspaceIDs[0] != plan.Plan.WorkspaceID {
					return domain.Fail("PLAN_BLOCKED", "The plan belongs to another workspace.")
				}
				if plan.RequestDigest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This request ID belongs to another plan.")
				}
				if err := s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
					return err
				}
				result = plan
				return nil
			}
		}
		for _, plan := range plans {
			if plan.Plan.ID != planID {
				continue
			}
			if len(workspaceIDs) > 0 && workspaceIDs[0] != "" && workspaceIDs[0] != plan.Plan.WorkspaceID {
				return domain.Fail("PLAN_BLOCKED", "The plan belongs to another workspace.")
			}
			if err := s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
				return err
			}
			resolution, err := validateFileResolution(plan, resolutions)
			if err != nil {
				return err
			}
			if view.Snapshot.CatalogRevision() != plan.Plan.CatalogRevision || view.Snapshot.Local.Revision != plan.Plan.LocalRevision {
				return domain.Fail("PLAN_STALE", "Settings changed after this blocked plan. Plan the change again.")
			}
			change := Change{
				Command: plan.Command, WorkspaceID: plan.Plan.WorkspaceID,
				RequestID: requestID, RequestDigest: digest, Arguments: domain.Clone(plan.Arguments),
			}
			seed := &FileDraft{OperationID: domain.ID("op"), NewID: plan.File.NewID}
			switch argString(resolution, "choice") {
			case "skip":
				seed.Skip = true
			case "bind-existing":
				if change.Command != "category.add" {
					return domain.Fail("INVALID_ARGUMENT", "Existing-directory adoption is only available for a new category.")
				}
				seed.Adopt = true
			case "choose-placement":
				w, _ := view.Snapshot.Find(change.WorkspaceID)
				if err := resolveFilePlacement(w, &change, resolution); err != nil {
					return err
				}
			default:
				return domain.Fail("INVALID_ARGUMENT", "The selected resolution is unavailable for local file plans.")
			}
			request := map[string]any{
				"apiVersion": 1, "requestId": requestID, "command": change.Command,
				"mode": "plan", "workspaceId": plan.Plan.WorkspaceID, "arguments": change.Arguments,
			}
			if err := s.Validator.CheckTyped("request", request, nil); err != nil {
				return err
			}
			result, err = s.prepareFiles(ctx, root, view, change, persist, seed)
			return err
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The blocked plan was not found.")
	})
	return result, err
}

func validateFileResolution(plan WorkspacePlan, resolutions []map[string]any) (map[string]any, error) {
	if plan.File == nil || plan.Plan.State != "blocked" {
		return nil, domain.Fail("PLAN_BLOCKED", "Only a blocked file plan can be resolved here.")
	}
	if len(resolutions) != 1 || len(plan.Plan.Conflicts) != 1 {
		return nil, domain.Fail("INVALID_ARGUMENT", "Resolve every conflict explicitly; this file planner expects one placement decision.")
	}
	conflictRaw, _ := json.Marshal(plan.Plan.Conflicts[0])
	var conflict map[string]any
	_ = json.Unmarshal(conflictRaw, &conflict)
	resolution := resolutions[0]
	if argString(resolution, "conflictId") != argString(conflict, "id") {
		return nil, domain.Fail("INVALID_ARGUMENT", "The conflict ID does not match this plan.")
	}
	choice := argString(resolution, "choice")
	allowed := false
	for _, value := range conflict["choices"].([]any) {
		if value == choice {
			allowed = true
		}
	}
	if !allowed {
		return nil, domain.Fail("INVALID_ARGUMENT", "This resolution is not allowed for the conflict.")
	}
	return resolution, nil
}

func resolveFilePlacement(w *domain.Workspace, change *Change, resolution map[string]any) error {
	args := change.Arguments
	if change.Command == "trash.restore" {
		destination := argString(resolution, "relativePath")
		if destination == "" {
			return domain.Fail("INVALID_ARGUMENT", "Choose a relative restore destination.")
		}
		args["destination"] = destination
		return nil
	}
	if change.Command == "repo.bind" {
		relativePath := argString(resolution, "relativePath")
		if relativePath == "" {
			return domain.Fail("INVALID_ARGUMENT", "Choose a relative path for the repository binding.")
		}
		args["relativePath"] = relativePath
		return nil
	}
	nameKey, parentKey := "name", "parentId"
	switch change.Command {
	case "repo.add", "repo.rename", "repo.move", "repo.edit":
		nameKey, parentKey = "directoryName", "categoryId"
	}
	if name, present := resolution["name"]; present {
		args[nameKey] = name
	}
	if parent, present := resolution["parentId"]; present {
		args[parentKey] = parent
	}
	if relative, present := resolution["relativePath"]; present {
		args["relativePath"] = relative
	}

	switch change.Command {
	case "category.rename", "category.move", "category.edit":
		c := editCategory(w, argString(args, "categoryId"))
		name, hasName := args["name"]
		parent, hasParent := args["parentId"]
		if !hasName {
			name = c.Name
		}
		if !hasParent {
			parent = c.ParentID
		}
		change.Command = "category.edit"
		change.Arguments = map[string]any{"categoryId": c.ID, "name": name, "parentId": parent}
	case "repo.rename", "repo.move", "repo.edit":
		r := editRepo(w, argString(args, "repositoryId"))
		if _, present := args["directoryName"]; !present {
			args["directoryName"] = r.DirectoryName
		}
		if _, present := args["categoryId"]; !present {
			args["categoryId"] = r.CategoryID
		}
		change.Command = "repo.edit"
		delete(args, "name")
		delete(args, "relativePath")
	}
	return nil
}
