package storage

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"warigari/internal/domain"
)

func (r *WorkspaceUpdate) indexRows() map[string]*UpdateRow {
	rows := make(map[string]*UpdateRow, len(r.Projects))
	for i := range r.Projects {
		row := &r.Projects[i]
		rows[row.ID] = row
	}
	return rows
}

func (j *updateJournal) finishGroup() {
	j.Groups = j.Groups[1:]
	if len(j.Groups) == 0 {
		j.Report.State = "complete"
	}
}

// A pull may have committed its Git journal just before the workspace
// checkpoint was interrupted. Only consume a matching, finalized batch.
func (s *Store) recoverUpdateGroups(ctx context.Context, j *updateJournal) error {
	if len(j.Groups) == 0 {
		return nil
	}
	rows := j.Report.indexRows()
	return s.locked(ctx, false, func(root *os.Root) error {
		for len(j.Groups) > 0 {
			g := j.Groups[0]
			if !updateID.MatchString(g.PlanID) {
				return domain.Fail("SCHEMA_INVALID", "Invalid update group identity.")
			}
			b, err := s.readGitBatchFile(root, gitOperationID(g.PlanID))
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if b.Plan.Command != "repo.pull" || b.Plan.Plan.ID != g.PlanID || b.Plan.Plan.WorkspaceID != j.Report.Workspace ||
				b.Digest != g.Fingerprint || gitFingerprint(b.Plan) != g.Fingerprint || len(b.Items) != len(g.IDs) {
				return domain.Fail("SCHEMA_INVALID", "The Git journal does not match this workspace update.")
			}
			for i, id := range g.IDs {
				if b.Items[i].EntityID != id || rows[id] == nil || rows[id].State != "ready" {
					return domain.Fail("SCHEMA_INVALID", "The recorded update targets differ from the approved selection.")
				}
			}
			if b.Finished == nil || b.State == "running" || b.State == "interrupted" || b.State != gitBatchOutcome(b.Items) {
				return domain.Fail("STATE_LOCKED", "Inspect the unfinished Git operation in History before continuing this update.")
			}
			if err := recordUpdateBatch(b, rows, &j.Report); err != nil {
				return err
			}
			j.finishGroup()
		}
		return nil
	})
}

// Retry only creates a new review. It cannot approve the previous targets.
func (s *Store) RetryFailedUpdate(ctx context.Context, ws, id string) (WorkspaceUpdate, error) {
	prior, err := s.WorkspaceUpdateResult(ctx, ws, id, false)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	if prior.State != "complete" {
		return WorkspaceUpdate{}, domain.Fail("PLAN_BLOCKED", "Finish the reviewed update before retrying failures.")
	}
	failed := map[string]bool{}
	for _, row := range prior.Projects {
		if row.State == "failed" {
			failed[row.ID] = true
		}
	}
	if len(failed) == 0 {
		return WorkspaceUpdate{}, domain.Fail("INVALID_ARGUMENT", "This update has no failed projects.")
	}
	limit := prior.Concurrency
	if limit == 0 {
		limit = 4
	}
	return s.prepareUpdate(ctx, ws, true, limit, id, failed)
}

// Read the latest local checkpoint, including reports created by another
// browser or the CLI. File times order reports but never authorize execution.
func (s *Store) LatestWorkspaceUpdate(ctx context.Context, ws string) (WorkspaceUpdate, error) {
	type candidate struct {
		id       string
		modified time.Time
	}
	var candidates []candidate
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		entries, err := list(root, "workspace-updates")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || !updateID.MatchString(id) {
				continue
			}
			info, err := root.Lstat("workspace-updates/" + entry.Name())
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return domain.Fail("IO_FAILED", "Invalid workspace update file.")
			}
			candidates = append(candidates, candidate{id, info.ModTime()})
		}
		return nil
	})
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if diff := b.modified.Compare(a.modified); diff != 0 {
			return diff
		}
		return strings.Compare(b.id, a.id)
	})
	for _, entry := range candidates {
		r, err := s.WorkspaceUpdateResult(ctx, ws, entry.id, false)
		if err == nil {
			return r, nil
		}
		if gitProblemCode(err) != "RESOURCE_NOT_FOUND" {
			return WorkspaceUpdate{}, err
		}
	}
	return WorkspaceUpdate{}, domain.Fail("RESOURCE_NOT_FOUND", "No saved update for this workspace.")
}
