package storage

import (
	"context"
	"errors"
	"os"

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
	i, proof, err := s.beginUpdate(ctx, ws, true, limit, "", "", id, failed, nil)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	return s.prepareIntent(ctx, i, proof)
}

// A failed or completed batch is final. Only unstarted groups are candidates.
func remainingTargets(j updateJournal) (map[string]bool, error) {
	if j.Retired {
		return nil, domain.Fail("PLAN_STALE", "This plan has been retired. Open the latest update.")
	}
	if j.Intent == nil || j.Report.State != "planned" || len(j.Groups) == 0 {
		return nil, domain.Fail("PLAN_BLOCKED", "Choose an unfinished update with a recorded selection.")
	}
	rows := j.Report.indexRows()
	invalid := domain.Fail("SCHEMA_INVALID", "The remaining groups do not match the recorded selection.")
	if len(rows) != len(j.Report.Projects) {
		return nil, invalid
	}
	selected := map[string]bool{}
	for _, g := range j.Groups {
		if !updateID.MatchString(g.PlanID) || len(g.IDs) == 0 || g.Fingerprint == "" {
			return nil, invalid
		}
		for _, id := range g.IDs {
			row := rows[id]
			if selected[id] || j.Intent.Targets[id] == "" || row == nil || row.State != "ready" || row.Target == "" {
				return nil, invalid
			}
			selected[id] = true
		}
	}
	for _, row := range j.Report.Projects {
		if row.State == "ready" && !selected[row.ID] {
			return nil, invalid
		}
		if row.Reason == "VERIFY_REQUIRED" {
			return nil, domain.Fail("PLAN_BLOCKED", "Verify the uncertain pull in History before starting a new update.")
		}
	}
	return selected, nil
}

func (s *Store) ReplanRemaining(ctx context.Context, ws, plan string) (WorkspaceUpdate, error) {
	return s.replanRemaining(ctx, ws, plan, "", "")
}

func (s *Store) replanRemaining(ctx context.Context, ws, plan, id, review string) (WorkspaceUpdate, error) {
	if !updateID.MatchString(plan) {
		return WorkspaceUpdate{}, domain.Fail("INVALID_ARGUMENT", "Select a saved update.")
	}
	lock := s.batchLock(plan)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return WorkspaceUpdate{}, domain.Fail("STATE_LOCKED", "This workspace update is running.")
	}
	defer lock.Close()
	j, err := s.loadUpdate(ctx, ws, plan)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	if err = s.recoverUpdateGroups(ctx, &j); err != nil {
		return WorkspaceUpdate{}, err
	}
	selection, err := remainingTargets(j)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	i, proof, err := s.beginUpdate(ctx, ws, true, j.Report.Concurrency, id, review, plan, selection, &j)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	return s.prepareIntent(ctx, i, proof)
}
