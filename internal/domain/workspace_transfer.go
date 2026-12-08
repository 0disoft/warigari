package domain

import (
	"encoding/json"
	"slices"
	"strings"
)

const workspaceTransferFormat = "warigari.workspace-transfer"

type WorkspaceTransfer struct {
	Format  string  `json:"format"`
	Version int     `json:"schemaVersion"`
	Catalog Catalog `json:"catalog"`
}

type WorkspaceTransferConflict struct {
	Code       string `json:"code"`
	EntityID   string `json:"entityId"`
	Path       string `json:"path"`
	ExistingID string `json:"existingId,omitempty"`
}

type WorkspaceImportReview struct {
	Review        string                      `json:"review"`
	WorkspaceID   string                      `json:"workspaceId"`
	WorkspaceName string                      `json:"workspaceName"`
	Created       bool                        `json:"created"`
	Categories    int                         `json:"categories"`
	Repositories  int                         `json:"repositories"`
	Conflicts     []WorkspaceTransferConflict `json:"conflicts"`
	Applied       bool                        `json:"applied"`
}

func ExportWorkspace(workspace Workspace, categoryID string) (WorkspaceTransfer, error) {
	paths := WorkspacePaths(workspace)
	scope := ""
	if categoryID != "" {
		if !slices.ContainsFunc(workspace.Categories, func(item Category) bool { return item.ID == categoryID }) {
			return WorkspaceTransfer{}, Fail("RESOURCE_NOT_FOUND", "The export category is not in this workspace.")
		}
		scope = paths[categoryID]
	}
	portable := Workspace{ID: workspace.ID, Name: workspace.Name, Scan: Scan{Disabled: []string{}, Patterns: []string{}},
		Categories: []Category{}, Repositories: []Repository{}}
	inScope := func(p string) bool { return scope == "" || p == scope || strings.HasPrefix(p, scope+"/") }
	for _, item := range workspace.Categories {
		p := paths[item.ID]
		if inScope(p) || strings.HasPrefix(scope, p+"/") {
			portable.Categories = append(portable.Categories, item)
		}
	}
	for _, item := range workspace.Repositories {
		if inScope(paths[item.ID]) {
			item.Tags, item.Description = nil, ""
			portable.Repositories = append(portable.Repositories, item)
		}
	}
	catalog := EmptyCatalog()
	catalog.Workspaces = append(catalog.Workspaces, portable)
	if slices.ContainsFunc(portable.Repositories, func(repo Repository) bool { return repo.Source != nil }) {
		catalog.Version = 2
	}
	return WorkspaceTransfer{Format: workspaceTransferFormat, Version: catalog.Version, Catalog: catalog.Canonical()}, nil
}

func DecodeWorkspaceTransfer(raw []byte, validator *Validator) (Workspace, error) {
	value, err := Parse(raw)
	if err != nil {
		return Workspace{}, err
	}
	fields := object(value)
	if len(fields) != 3 || fields["format"] != workspaceTransferFormat || fields["catalog"] == nil {
		return Workspace{}, Fail("SCHEMA_INVALID", "Provide a Warigari workspace transfer document.")
	}
	version, _ := fields["schemaVersion"].(json.Number)
	if version != "1" && version != "2" {
		return Workspace{}, Fail("SCHEMA_UNSUPPORTED", "This workspace transfer version is not supported.")
	}
	if object(fields["catalog"])["schemaVersion"] != version {
		return Workspace{}, Fail("SCHEMA_INVALID", "The transfer and catalog versions must agree.")
	}
	if err := validator.Check("catalog", fields["catalog"], nil); err != nil {
		return Workspace{}, err
	}
	if len(array(object(fields["catalog"])["workspaces"])) != 1 {
		return Workspace{}, Fail("SCHEMA_INVALID", "A transfer must contain exactly one workspace.")
	}
	var transfer WorkspaceTransfer
	if err := json.Unmarshal(raw, &transfer); err != nil {
		return Workspace{}, Fail("SCHEMA_INVALID", "The workspace transfer could not be decoded.")
	}
	workspace := transfer.Catalog.Workspaces[0]
	if len(workspace.Scan.Disabled) != 0 || len(workspace.Scan.Patterns) != 0 {
		return Workspace{}, Fail("SCHEMA_INVALID", "A transfer cannot contain discovery settings.")
	}
	for _, item := range workspace.Repositories {
		if len(item.Tags) != 0 || item.Description != "" {
			return Workspace{}, Fail("SCHEMA_INVALID", "A transfer cannot contain repository notes.")
		}
	}
	return workspace, nil
}

func ReviewWorkspaceImport(current Catalog, incoming Workspace) (Catalog, WorkspaceImportReview) {
	review := WorkspaceImportReview{WorkspaceID: incoming.ID, WorkspaceName: incoming.Name, Created: true,
		Conflicts: []WorkspaceTransferConflict{}}
	result := current
	result.Workspaces = slices.Clone(current.Workspaces)
	index := -1
	owner := map[string]string{}
	var target Workspace
	for i, workspace := range current.Workspaces {
		if workspace.ID == incoming.ID {
			index, target, review.Created = i, workspace, false
			if workspace.Name != incoming.Name {
				review.Conflicts = append(review.Conflicts, WorkspaceTransferConflict{"id", incoming.ID, incoming.Name, workspace.ID})
			}
		} else if Fold(workspace.Name) == Fold(incoming.Name) {
			review.Conflicts = append(review.Conflicts, WorkspaceTransferConflict{"workspace-name", incoming.ID, incoming.Name, workspace.ID})
		}
		for _, item := range workspace.Categories {
			owner[item.ID] = workspace.ID
		}
		for _, item := range workspace.Repositories {
			owner[item.ID] = workspace.ID
		}
	}
	if review.Created {
		target = incoming
		target.Categories, target.Repositories = []Category{}, []Repository{}
	} else {
		target.Categories = slices.Clone(target.Categories)
		target.Repositories = slices.Clone(target.Repositories)
	}
	localPaths := WorkspacePaths(target)
	byPath := make(map[string]string, len(localPaths))
	for id, p := range localPaths {
		byPath[Fold(p)] = id
	}
	paths := WorkspacePaths(incoming)
	newEntry := func(id string, same bool) bool {
		p := paths[id]
		if present := owner[id]; present != "" {
			if present != incoming.ID || !same {
				review.Conflicts = append(review.Conflicts, WorkspaceTransferConflict{"id", id, p, id})
			}
			return false
		}
		if other := byPath[Fold(p)]; other != "" {
			review.Conflicts = append(review.Conflicts, WorkspaceTransferConflict{"path", id, p, other})
			return false
		}
		return true
	}
	categories := map[string]Category{}
	for _, item := range target.Categories {
		categories[item.ID] = item
	}
	repositories := map[string]Repository{}
	for _, item := range target.Repositories {
		repositories[item.ID] = item
	}
	equalParent := func(a, b *string) bool { return a == b || (a != nil && b != nil && *a == *b) }
	for _, item := range incoming.Categories {
		here := categories[item.ID]
		if newEntry(item.ID, equalParent(item.ParentID, here.ParentID) && item.Name == here.Name) {
			target.Categories = append(target.Categories, item)
			review.Categories++
		}
	}
	for _, item := range incoming.Repositories {
		here := repositories[item.ID]
		sourceMatches := item.Source == nil || Hash(item.Source) == Hash(RepositorySourceFor(here))
		if newEntry(item.ID, equalParent(item.CategoryID, here.CategoryID) && item.DirectoryName == here.DirectoryName && SameGitHub(item.GitHub, here.GitHub) && sourceMatches) {
			target.Repositories = append(target.Repositories, item)
			review.Repositories++
		}
	}
	if index < 0 {
		result.Workspaces = append(result.Workspaces, target)
	} else {
		result.Workspaces[index] = target
	}
	return result, review
}
