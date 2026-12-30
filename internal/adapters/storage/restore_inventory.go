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
	result, repos := selectRestorePage(*workspace, bindings, omit, search, page, onlySelected, ids)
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
		repo := &repos[i]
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
func selectRestorePage(workspace domain.Workspace, bindings map[string]*domain.Binding, omit map[string]string,
	search string, page int, onlySelected bool, ids []string) (RestoreInventory, []domain.Repository) {
	query := strings.ToLower(strings.TrimSpace(search))
	var paths map[string]string
	if query != "" {
		paths = domain.WorkspacePaths(workspace)
	}
	repos := workspace.Repositories
	total := len(repos)
	filtered := onlySelected || len(omit) != 0 || query != ""
	var matches []int
	if filtered {
		var selected map[string]bool
		if onlySelected {
			selected = projectIDSet(ids)
		}
		for i := range repos {
			id := repos[i].ID
			if omit[id] != "" || (onlySelected && !selected[id]) {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(paths[id]), query) {
				b := bindings[id]
				if b == nil || !strings.Contains(strings.ToLower(b.ActualPath), query) {
					continue
				}
			}
			matches = append(matches, i)
		}
		total = len(matches)
	}
	pageCount := max(1, (total+restorePageSize-1)/restorePageSize)
	page = min(page, pageCount)
	start := (page - 1) * restorePageSize
	end := min(start+restorePageSize, total)
	if filtered {
		workspace.Repositories = make([]domain.Repository, 0, end-start)
		for _, i := range matches[start:end] {
			workspace.Repositories = append(workspace.Repositories, repos[i])
		}
	} else {
		workspace.Repositories = repos[start:end]
	}
	// Without a path search, only the visible repositories need desired paths.
	if paths == nil {
		paths = domain.WorkspacePaths(workspace)
	}
	rows := make([]RestoreInventoryRow, len(workspace.Repositories))
	for i, repo := range workspace.Repositories {
		rows[i] = RestoreInventoryRow{ID: repo.ID, DesiredPath: paths[repo.ID], Clonable: repo.GitHub != nil, CanSetGitLab: repo.GitHub == nil}
		if b := bindings[repo.ID]; b != nil {
			rows[i].ActualPath = &b.ActualPath
		}
	}
	return RestoreInventory{Page: page, PageCount: pageCount, Total: total, Repositories: rows}, workspace.Repositories
}
