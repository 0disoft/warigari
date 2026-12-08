package storage

import (
	"context"
	"errors"
	"os"
	"time"

	"warigari/internal/domain"
)

type RestoreOutcome struct {
	WorkspaceID     string        `json:"workspaceId"`
	Root            string        `json:"root"`
	CatalogRevision string        `json:"catalogRevision"`
	LocalRevision   string        `json:"localRevision"`
	Clone           *RestoreClone `json:"clone"`
}

type RestoreClone struct {
	PlanID      string             `json:"planId"`
	OperationID string             `json:"operationId"`
	State       string             `json:"state"`
	Items       []RestoreCloneItem `json:"items"`
}

type RestoreCloneItem struct {
	RepositoryID string             `json:"repositoryId"`
	Path         string             `json:"path"`
	State        string             `json:"state"`
	JournalState string             `json:"journalState"`
	Error        *domain.Diagnostic `json:"error,omitempty"`
}

func isRestoreClone(batch GitBatch) bool {
	return batch.Plan.Command == "repo.clone" && argString(batch.Plan.Arguments, "alternateName") == ""
}

func (s *Store) RestoreOutcome(ctx context.Context, workspaceID, planID string) (RestoreOutcome, error) {
	var result RestoreOutcome
	if planID != "" && !planFile.MatchString(planID+".json") {
		return result, domain.Fail("INVALID_ARGUMENT", "Provide one valid Git plan ID.")
	}
	err := s.locked(ctx, false, func(data *os.Root) error {
		view, err := s.load(data, true)
		if err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil || local == nil || local.Root == "" {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace has no root on this device.")
		}
		result = RestoreOutcome{WorkspaceID: workspaceID, Root: local.Root,
			CatalogRevision: view.Snapshot.CatalogRevision(), LocalRevision: view.Snapshot.Local.Revision}
		batch, err := s.restoreCloneJournal(ctx, data, workspaceID, planID)
		if err != nil || batch == nil {
			return err
		}
		if !isRestoreClone(*batch) || batch.Plan.Plan.WorkspaceID != workspaceID ||
			batch.DeviceID != view.Snapshot.Local.DeviceID {
			return nil
		}
		clone := &RestoreClone{PlanID: batch.Plan.Plan.ID, OperationID: batch.ID, State: batch.State,
			Items: make([]RestoreCloneItem, 0, len(batch.Items))}
		result.Clone = clone
		var root *os.Root
		if local.Root == batch.Plan.Root {
			root, _ = os.OpenRoot(local.Root)
			if root != nil {
				defer root.Close()
			}
		}
		bindings := bindingsByID(local)
		for i, item := range batch.Items {
			if ctx.Err() != nil {
				return domain.Fail("CANCELLED", "The restore outcome request was cancelled.")
			}
			path := batch.Plan.Targets[i].Path
			report := RestoreCloneItem{RepositoryID: item.EntityID, Path: path, State: "unconfirmed",
				JournalState: item.State, Error: item.Error}
			bound, repo := bindings[item.EntityID], editRepo(workspace, item.EntityID)
			if repo != nil && bound != nil && bound.ActualPath == path && item.StageIdentity != "" &&
				matchesNativeDirectoryIdentity(bound, item.StageIdentity) {
				gitlab, err := gitLabForRepository(data, *repo)
				if err != nil {
					return err
				}
				if repositoryBindingVerified(ctx, root, bound, *repo, gitlab, &s.restoreGitConfig) {
					report.State = "connected"
				}
			}
			if report.State != "connected" && (item.State == "failed" || item.State == "cancelled") {
				report.State = item.State
			}
			clone.Items = append(clone.Items, report)
		}
		return nil
	})
	return result, err
}

// Plan-derived IDs avoid opening the history index during post-apply verification.
// The index also resolves older random journal IDs and the most recent clone.
func (s *Store) restoreCloneJournal(ctx context.Context, data *os.Root, workspaceID, planID string) (*GitBatch, error) {
	if data == nil {
		return nil, nil
	}
	dir, err := data.Lstat("git-operations")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() {
		return nil, domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
	}
	if planID != "" {
		batch, err := s.readGitBatchFile(data, gitOperationID(planID))
		if err == nil && batch.Plan.Plan.ID == planID {
			return &batch, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	index, _, err := s.refreshHistoryIndex(ctx, data)
	if err != nil {
		return nil, err
	}
	var latest string
	var started time.Time
	for _, entry := range index {
		if entry.RestoreWorkspace != workspaceID || planID != "" && entry.RestorePlan != planID {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, entry.RestoreStarted)
		if err == nil && (latest == "" || at.After(started) || at.Equal(started) && entry.Summary.ID > latest) {
			latest, started = entry.Summary.ID, at
		}
	}
	if latest == "" {
		return nil, nil
	}
	batch, err := s.readGitBatchFile(data, latest)
	return &batch, err
}
