package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"

	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

const restoreSelectionLimit = 512

var restoreRepositoryID = regexp.MustCompile(`^repo_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type savedRestoreProject struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type savedRestoreSelection struct {
	Version     int                   `json:"schemaVersion"`
	WorkspaceID string                `json:"workspaceId"`
	Projects    []savedRestoreProject `json:"projects"`
}

type RestoreSelectionEntry struct {
	ID           string `json:"id"`
	PreviousPath string `json:"previousPath"`
	DesiredPath  string `json:"desiredPath,omitempty"`
	ActualPath   string `json:"actualPath,omitempty"`
	State        string `json:"state"`
	Moved        bool   `json:"moved"`
}

type RestoreSelection struct {
	WorkspaceID string                  `json:"workspaceId"`
	Revision    string                  `json:"revision"`
	Limit       int                     `json:"limit"`
	Entries     []RestoreSelectionEntry `json:"entries"`
}

func readRestoreSelection(root *os.Root, snapshot domain.Snapshot, workspaceID string) (savedRestoreSelection, string, error) {
	empty := savedRestoreSelection{Version: 1, WorkspaceID: workspaceID, Projects: []savedRestoreProject{}}
	if root == nil {
		return empty, "", nil
	}
	raw, err := read(root, "restore-projects-"+workspaceID+".json")
	if errors.Is(err, os.ErrNotExist) {
		return empty, "", nil
	}
	if err != nil {
		return empty, "", err
	}
	var saved savedRestoreSelection
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if _, err := domain.Parse(raw); err != nil || decoder.Decode(&saved) != nil || saved.Version != 1 ||
		saved.WorkspaceID != workspaceID || saved.Projects == nil || len(saved.Projects) > restoreSelectionLimit {
		return empty, "", domain.Fail("SCHEMA_INVALID", "The saved restore selection could not be read.")
	}
	seen := map[string]bool{}
	for _, item := range saved.Projects {
		if !restoreRepositoryID.MatchString(item.ID) || seen[item.ID] || fileops.Relative(item.Path, false) != nil {
			return empty, "", domain.Fail("SCHEMA_INVALID", "The saved restore selection contains an invalid repository or path.")
		}
		seen[item.ID] = true
	}
	policy, err := readPolicy(root, snapshot.Local.DeviceID)
	if err != nil {
		return empty, "", err
	}
	w, local := snapshot.Find(workspaceID)
	if w == nil {
		return empty, "", domain.Fail("RESOURCE_NOT_FOUND", "The restore workspace was not found.")
	}
	omitted := policy.omitted(w, local)
	saved.Projects = slices.DeleteFunc(saved.Projects, func(item savedRestoreProject) bool { return omitted[item.ID] != "" })
	return saved, policy.selectionRevision(raw), nil
}
func (p placementPolicy) selectionRevision(raw []byte) string {
	if p.Revision == "" {
		return domain.Digest(raw)
	}
	return domain.Hash([]string{domain.Digest(raw), p.Revision})
}

// RestoreProjects reads or replaces only this device's saved selection.
// A nil revision reads. A non-nil revision compares the last observed selection.
func (s *Store) RestoreProjects(ctx context.Context, workspaceID string, expected *string, ids []string) (RestoreSelection, error) {
	return s.restoreProjects(ctx, workspaceID, expected, ids, true)
}

func (s *Store) RestoreProjectMetadata(ctx context.Context, workspaceID string, expected *string, ids []string) (RestoreSelection, error) {
	return s.restoreProjects(ctx, workspaceID, expected, ids, false)
}

func (s *Store) restoreProjects(ctx context.Context, workspaceID string, expected *string, ids []string, verify bool) (RestoreSelection, error) {
	var result RestoreSelection
	var selected []savedRestoreProject
	var observedLocal *domain.LocalWorkspace
	var paths map[string]string
	var repositories map[string]domain.Repository
	gitLabProjects := map[string]string{}
	err := s.locked(ctx, expected != nil, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace for this restore selection was not found.")
		}
		name := "restore-projects-" + workspace.ID + ".json"
		saved, revision, err := readRestoreSelection(root, view.Snapshot, workspace.ID)
		if err != nil {
			return err
		}
		if expected != nil && *expected != revision {
			return domain.Fail("PLAN_STALE", "The saved restore selection changed. Reload it before saving.")
		}
		if expected == nil && len(saved.Projects) == 0 {
			result = RestoreSelection{WorkspaceID: workspace.ID, Revision: revision, Limit: restoreSelectionLimit}
			return nil
		}
		paths = domain.WorkspacePaths(*workspace)
		repositories = make(map[string]domain.Repository, len(workspace.Repositories))
		for _, repo := range workspace.Repositories {
			repositories[repo.ID] = repo
		}
		var policy placementPolicy
		if expected != nil {
			policy, err = readPolicy(root, view.Snapshot.Local.DeviceID)
			if err != nil {
				return err
			}
			omit := policy.omitted(workspace, local)
			for _, id := range ids {
				if omit[id] != "" {
					return excludedError()
				}
			}

			saved.Projects, err = selectRestoreProjects(saved.Projects, repositories, paths, ids)
			if err != nil {
				return err
			}
		}
		if verify {
			for _, item := range saved.Projects {
				if repo, present := repositories[item.ID]; present {
					gitLabProjects[item.ID], err = gitLabForRepository(root, repo)
					if err != nil {
						return err
					}
				}
			}
		}
		if expected != nil {
			raw, err := domain.Encode(saved)
			if err != nil {
				return err
			}
			if revision != policy.selectionRevision(raw) {
				if err := atomic(root, name, raw); err != nil {
					return err
				}
				revision = policy.selectionRevision(raw)
			}
		}
		result = RestoreSelection{WorkspaceID: workspace.ID, Revision: revision, Limit: restoreSelectionLimit}
		selected, observedLocal = saved.Projects, local
		return nil
	})
	if err == nil {
		result.Entries = s.describeRestoreProjects(ctx, selected, observedLocal, repositories, paths, gitLabProjects, verify)
	}
	return result, err
}

func selectRestoreProjects(saved []savedRestoreProject, repositories map[string]domain.Repository, paths map[string]string, ids []string) ([]savedRestoreProject, error) {
	if len(ids) > restoreSelectionLimit {
		return nil, domain.Fail("INVALID_ARGUMENT", "Save up to 512 repositories in one restore selection.")
	}
	previous := make(map[string]string, len(saved))
	for _, item := range saved {
		previous[item.ID] = item.Path
	}
	seen := map[string]bool{}
	selection := make([]savedRestoreProject, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, domain.Fail("INVALID_ARGUMENT", "A restore selection cannot repeat repository IDs.")
		}
		seen[id] = true
		p := previous[id]
		if _, exists := repositories[id]; exists {
			p = paths[id]
		}
		if p == "" {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "A selected repository was not found in this workspace or its saved selection.")
		}
		if err := fileops.Relative(p, false); err != nil {
			return nil, err
		}
		selection = append(selection, savedRestoreProject{ID: id, Path: p})
	}
	slices.SortFunc(selection, func(a, b savedRestoreProject) int {
		return strings.Compare(a.ID, b.ID)
	})
	return selection, nil
}

func (s *Store) describeRestoreProjects(ctx context.Context, saved []savedRestoreProject, local *domain.LocalWorkspace, repositories map[string]domain.Repository, paths, gitLabProjects map[string]string, verify bool) []RestoreSelectionEntry {
	var root *os.Root
	if verify && local != nil && len(saved) != 0 {
		root, _ = os.OpenRoot(local.Root)
		if root != nil {
			defer root.Close()
		}
	}
	bindings := bindingsByID(local)
	rows := make([]RestoreSelectionEntry, 0, len(saved))
	for _, item := range saved {
		row := RestoreSelectionEntry{ID: item.ID, PreviousPath: item.Path, State: "missing"}
		if repo, exists := repositories[item.ID]; exists {
			row.DesiredPath = paths[item.ID]
			row.Moved = row.DesiredPath != row.PreviousPath
			if b := bindings[item.ID]; b != nil {
				row.ActualPath = b.ActualPath
				row.Moved = row.Moved || row.ActualPath != row.DesiredPath
			}
			row.State = "unconfirmed"
			if verify {
				b := bindings[item.ID]
				gitlab := gitLabProjects[item.ID]
				verified := repositoryBindingVerified(ctx, root, b, repo, gitlab, &s.restoreGitConfig)
				row.State = savedProjectState(root, local != nil, b, row.DesiredPath, repo.GitHub != nil || gitlab != "", verified)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func savedProjectState(root *os.Root, hasRoot bool, binding *domain.Binding, desired string, clonable, verified bool) string {
	switch {
	case hasRoot && root == nil:
		return "unconfirmed"
	case binding != nil && (binding.Orphaned || !verified):
		return "conflict"
	case binding != nil && binding.ActualPath == desired:
		return "connected"
	case root != nil:
		if _, err := root.Lstat(desired); !errors.Is(err, os.ErrNotExist) {
			return "conflict"
		}
	}
	if binding != nil {
		return "connected"
	}
	if !clonable {
		return "local-only"
	}
	return "pending"
}
