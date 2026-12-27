package storage

import (
	"context"
	"os"
	"strings"

	"warigari/internal/domain"
)

const restorePageSize = 8

type RestoreInventoryRow struct {
	ID               string  `json:"id"`
	DesiredPath      string  `json:"desiredPath"`
	ActualPath       *string `json:"actualPath"`
	IdentityVerified bool    `json:"identityVerified"`
	CanSetGitLab     bool    `json:"canSetGitLab,omitempty"`
	Clonable         bool    `json:"clonable"`
	State            string  `json:"state"`
}

type RestoreInventory struct {
	WorkspaceID     string                `json:"workspaceId"`
	Root            string                `json:"root"`
	CatalogRevision string                `json:"catalogRevision"`
	LocalRevision   string                `json:"localRevision"`
	Page            int                   `json:"page"`
	PageCount       int                   `json:"pageCount"`
	Total           int                   `json:"total"`
	Repositories    []RestoreInventoryRow `json:"repositories"`
}

func (s *Store) RestoreInventory(ctx context.Context, workspaceID, search string, page int, onlySelected bool, ids []string) (RestoreInventory, error) {
	if page < 1 || len(search) > 1024 || len(ids) > restoreSelectionLimit {
		return RestoreInventory{}, domain.Fail("INVALID_ARGUMENT", "Use a positive page, a search of up to 1024 bytes, and up to 512 selected repositories.")
	}
	view, err := s.Load(ctx)
	if err != nil {
		return RestoreInventory{}, err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	if workspace == nil || local == nil {
		return RestoreInventory{}, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found on this device.")
	}
	bindings := bindingsByID(local)
	policy, err := s.policy(view)
	if err != nil {
		return RestoreInventory{}, err
	}
	omit := policy.omitted(workspace, local)
	visible := *workspace
	visible.Repositories = nil
	for _, repo := range workspace.Repositories {
		if omit[repo.ID] == "" {
			visible.Repositories = append(visible.Repositories, repo)
		}
	}
	result := selectRestorePage(visible, bindings, search, page, onlySelected, ids)
	result.WorkspaceID, result.Root = workspace.ID, local.Root
	result.CatalogRevision, result.LocalRevision = view.Snapshot.CatalogRevision(), view.Snapshot.Local.Revision
	root, _ := os.OpenRoot(local.Root)
	if root != nil {
		defer root.Close()
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return result, err
	}
	defer data.Close()
	for i := range result.Repositories {
		if ctx.Err() != nil {
			return RestoreInventory{}, domain.Fail("CANCELLED", "The restore inventory request was cancelled.")
		}
		row := &result.Repositories[i]
		repo := editRepo(workspace, row.ID)
		var gitlab string
		if row.CanSetGitLab {
			gitlab, err = gitLabForRepository(data, *repo)
			if gitProblemCode(err) == "PLAN_BLOCKED" {
				row.State = "conflict"
				continue
			}
			if err != nil {
				return result, err
			}
			row.Clonable = gitlab != ""
		}
		b := bindings[row.ID]
		row.IdentityVerified = b != nil && repositoryBindingVerified(ctx, root, b, *repo, gitlab, &s.restoreGitConfig)
		row.State = savedProjectState(root, true, b, row.DesiredPath, row.Clonable, row.IdentityVerified)
	}
	return result, nil
}

// Search and select pages using catalog metadata before inspecting any paths.
func selectRestorePage(workspace domain.Workspace, bindings map[string]*domain.Binding, search string, page int, onlySelected bool, ids []string) RestoreInventory {
	paths := domain.WorkspacePaths(workspace)
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	query := strings.ToLower(strings.TrimSpace(search))
	matches := make([]RestoreInventoryRow, 0)
	for _, repo := range workspace.Repositories {
		if onlySelected && !selected[repo.ID] {
			continue
		}
		row := RestoreInventoryRow{ID: repo.ID, DesiredPath: paths[repo.ID], Clonable: repo.GitHub != nil, CanSetGitLab: repo.GitHub == nil}
		if b := bindings[repo.ID]; b != nil {
			row.ActualPath = &b.ActualPath
		}
		if query == "" || strings.Contains(strings.ToLower(row.DesiredPath), query) ||
			(row.ActualPath != nil && strings.Contains(strings.ToLower(*row.ActualPath), query)) {
			matches = append(matches, row)
		}
	}
	pageCount := max(1, (len(matches)+restorePageSize-1)/restorePageSize)
	page = min(page, pageCount)
	start := (page - 1) * restorePageSize
	return RestoreInventory{Page: page, PageCount: pageCount, Total: len(matches), Repositories: matches[start:min(start+restorePageSize, len(matches))]}
}
