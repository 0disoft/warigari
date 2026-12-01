package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func hasRecordedPlacement(b *domain.Binding, desired string) bool {
	return b != nil && b.ActualPath == desired && b.AppliedRevision != nil
}

func placementIdentityVerified(root *os.Root, b *domain.Binding) bool {
	if root == nil || b == nil || b.DirectoryIdentity == nil {
		return false
	}
	actual, err := fileops.ID(root, b.ActualPath)
	return err == nil && *b.DirectoryIdentity == domain.Digest([]byte(actual))
}

func (s *Store) RepositoryDirectory(ctx context.Context, workspaceID, repositoryID string) (string, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return "", err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	if workspace == nil || !slices.ContainsFunc(workspace.Repositories, func(repo domain.Repository) bool {
		return repo.ID == repositoryID
	}) {
		return "", domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found in the selected workspace.")
	}
	unavailable := domain.Fail("BINDING_AMBIGUOUS", "The repository folder is missing or its local binding could not be verified. Refresh project paths.")
	if local == nil || !filepath.IsAbs(local.Root) {
		return "", unavailable
	}
	b := binding(local, repositoryID)
	if b == nil || b.Orphaned || b.Kind != "repository" || fileops.Relative(b.ActualPath, false) != nil {
		return "", unavailable
	}
	root, err := os.OpenRoot(local.Root)
	if err != nil {
		return "", unavailable
	}
	defer root.Close()
	if !placementIdentityVerified(root, b) {
		return "", unavailable
	}
	return filepath.Join(local.Root, filepath.FromSlash(b.ActualPath)), nil
}

func (s *Store) Catalog(ctx context.Context, workspaceID string) (map[string]any, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	w, local := view.Snapshot.Find(workspaceID)
	if w == nil || local == nil {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
	}
	desired := domain.WorkspacePaths(*w)
	workspaceRoot, rootErr := os.OpenRoot(local.Root)
	if rootErr == nil {
		defer workspaceRoot.Close()
	}
	categories := []any{}
	repositories := []any{}
	orphans := []domain.Binding{}
	bindings := make(map[string]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindings[b.EntityID] = b
		if b.Orphaned {
			orphans = append(orphans, *b)
		}
	}
	data := func(id string) map[string]any {
		b := bindings[id]
		var actual *string
		verified := placementIdentityVerified(workspaceRoot, b)
		unapplied := true
		if b != nil {
			value := b.ActualPath
			actual = &value
			unapplied = !hasRecordedPlacement(b, desired[id]) || !verified ||
				b.Orphaned || local.TargetRevision == nil || *b.AppliedRevision != *local.TargetRevision
		}
		return map[string]any{"id": id, "desiredPath": desired[id], "actualPath": actual, "identityVerified": verified, "unapplied": unapplied}
	}
	for _, c := range w.Categories {
		row := data(c.ID)
		row["name"] = c.Name
		row["parentId"] = c.ParentID
		categories = append(categories, row)
	}
	for _, r := range w.Repositories {
		row := data(r.ID)
		row["directoryName"] = r.DirectoryName
		row["categoryId"] = r.CategoryID
		row["github"] = r.GitHub
		if len(r.Tags) > 0 {
			row["tags"] = r.Tags
		}
		if r.Description != "" {
			row["description"] = r.Description
		}
		repositories = append(repositories, row)
	}
	return map[string]any{"workspaceId": w.ID, "name": w.Name, "root": local.Root, "catalogRevision": view.Snapshot.CatalogRevision(), "localRevision": view.Snapshot.Local.Revision, "categories": categories, "repositories": repositories, "orphanBindings": orphans}, nil
}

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
			if plan.File == nil || plan.Plan.State != "blocked" {
				return domain.Fail("PLAN_BLOCKED", "Only a blocked file plan can be resolved here.")
			}
			if len(resolutions) != 1 || len(plan.Plan.Conflicts) != 1 {
				return domain.Fail("INVALID_ARGUMENT", "Resolve every conflict explicitly; this file planner expects one placement decision.")
			}
			conflictRaw, _ := json.Marshal(plan.Plan.Conflicts[0])
			var conflict map[string]any
			_ = json.Unmarshal(conflictRaw, &conflict)
			resolution := resolutions[0]
			if argString(resolution, "conflictId") != argString(conflict, "id") {
				return domain.Fail("INVALID_ARGUMENT", "The conflict ID does not match this plan.")
			}
			choice := argString(resolution, "choice")
			allowed := false
			for _, value := range conflict["choices"].([]any) {
				if value == choice {
					allowed = true
				}
			}
			if !allowed {
				return domain.Fail("INVALID_ARGUMENT", "This resolution is not allowed for the conflict.")
			}
			if view.Snapshot.CatalogRevision() != plan.Plan.CatalogRevision || view.Snapshot.Local.Revision != plan.Plan.LocalRevision {
				return domain.Fail("PLAN_STALE", "Settings changed after this blocked plan. Plan the change again.")
			}
			args := domain.Clone(plan.Arguments)
			command := plan.Command
			seed := &FileDraft{OperationID: domain.ID("op"), NewID: plan.File.NewID}
			switch choice {
			case "skip":
				seed.Skip = true
			case "bind-existing":
				if command != "category.add" {
					return domain.Fail("INVALID_ARGUMENT", "Existing-directory adoption is only available for a new category.")
				}
				seed.Adopt = true
			case "choose-placement":
				if command == "trash.restore" {
					destination := argString(resolution, "relativePath")
					if destination == "" {
						return domain.Fail("INVALID_ARGUMENT", "Choose a relative restore destination.")
					}
					args["destination"] = destination
					break
				}
				if command == "repo.bind" {
					relativePath := argString(resolution, "relativePath")
					if relativePath == "" {
						return domain.Fail("INVALID_ARGUMENT", "Choose a relative path for the repository binding.")
					}
					args["relativePath"] = relativePath
					break
				}
				if _, present := resolution["name"]; present {
					if command == "repo.add" {
						args["directoryName"] = resolution["name"]
					} else {
						args["name"] = resolution["name"]
					}
				}
				if _, present := resolution["relativePath"]; present {
					args["relativePath"] = resolution["relativePath"]
				}
				w, _ := view.Snapshot.Find(plan.Plan.WorkspaceID)
				switch command {
				case "category.rename", "category.move", "category.edit":
					c := editCategory(w, argString(args, "categoryId"))
					name := c.Name
					parent := any(c.ParentID)
					if value, exists := args["name"]; exists {
						name = value.(string)
					}
					if value, exists := args["parentId"]; exists {
						parent = value
					}
					if value, exists := resolution["parentId"]; exists {
						parent = value
					}
					command = "category.edit"
					args = map[string]any{"categoryId": c.ID, "name": name, "parentId": parent}
				case "repo.rename", "repo.move", "repo.edit":
					r := editRepo(w, argString(args, "repositoryId"))
					name := r.DirectoryName
					parent := any(r.CategoryID)
					if value, exists := args["directoryName"]; exists {
						name = value.(string)
					}
					if value, exists := resolution["name"]; exists {
						name = value.(string)
					}
					if value, exists := args["categoryId"]; exists {
						parent = value
					}
					if value, exists := resolution["parentId"]; exists {
						parent = value
					}
					command = "repo.edit"
					delete(args, "name")
					delete(args, "relativePath")
					args["directoryName"] = name
					args["categoryId"] = parent
				default:
					if value, exists := resolution["parentId"]; exists {
						key := "parentId"
						if command == "repo.add" {
							key = "categoryId"
						}
						args[key] = value
					}
				}
			default:
				return domain.Fail("INVALID_ARGUMENT", "The selected resolution is unavailable for local file plans.")
			}
			request := map[string]any{
				"apiVersion": 1, "requestId": requestID, "command": command,
				"mode": "plan", "workspaceId": plan.Plan.WorkspaceID, "arguments": args,
			}
			if err := s.Validator.CheckTyped("request", request, nil); err != nil {
				return err
			}
			result, err = s.prepareFiles(ctx, root, view, Change{Command: command, WorkspaceID: plan.Plan.WorkspaceID, RequestID: requestID, RequestDigest: digest, Arguments: args}, persist, seed)
			return err
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The blocked plan was not found.")
	})
	return result, err
}
