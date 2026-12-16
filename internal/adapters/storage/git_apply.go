package storage

import (
	"context"
	"os"
	"time"
	"warigari/internal/domain"
)

func (s *Store) GitApply(ctx context.Context, p GitPlan, requestID, digest string) (GitBatch, error) {
	if p.Offline && ctx.Value(offlineSeedKey{}) == nil {
		return GitBatch{}, domain.Fail("PLAN_BLOCKED", "Resume with the verified offline package.")
	}
	var batch GitBatch
	created := false
	e := s.locked(ctx, true, func(root *os.Root) error {
		view, e := s.load(root, true)
		if e != nil {
			return e
		}
		if e := requireApprovedJob(ctx, view.Snapshot.Catalog.Version == 2 && p.Command == "repo.clone"); e != nil {
			return e
		}
		if e = s.guardSync(root); e != nil {
			return e
		}
		if e = s.guardFileOperations(root); e != nil {
			return e
		}
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if b.RequestID == requestID {
				if b.Digest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This execution ID has another body.")
				}
				batch = b
				return nil
			}
			if b.Plan.Plan.ID == p.Plan.ID {
				batch = b
				return nil
			}
		}
		if p.Plan.DeviceID != view.Snapshot.Local.DeviceID {
			return domain.Fail("PLAN_DEVICE_MISMATCH", "This plan belongs to another device.")
		}
		if p.Plan.State != "ready" {
			return domain.Fail("PLAN_BLOCKED", "This Git plan cannot execute.")
		}
		if p.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || p.Plan.LocalRevision != view.Snapshot.Local.Revision {
			return domain.Fail("PLAN_STALE", "Workspace settings changed after Git planning.")
		}
		fresh, e := s.makeGitPlan(ctx, view, Change{Command: p.Command, WorkspaceID: p.Plan.WorkspaceID, Arguments: p.Arguments, RequestID: p.RequestID, RequestDigest: p.Digest}, &p)
		if e != nil {
			return e
		}
		if gitFingerprint(fresh) != gitFingerprint(p) {
			return domain.Fail("PLAN_STALE", "Git observations or the saved plan changed. Review a fresh plan.")
		}
		for _, b := range batches {
			if b.State != "running" && b.State != "interrupted" {
				continue
			}
			for _, a := range b.Plan.Targets {
				for _, t := range p.Targets {
					if a.Repository.ID == t.Repository.ID || (b.Plan.Root == p.Root && a.Path == t.Path) {
						return domain.Fail("STATE_LOCKED", "A selected repository already has running or interrupted Git work.")
					}
				}
			}
		}
		batch = GitBatch{Format: "warigari.git-batch", Version: 1, ID: gitOperationID(p.Plan.ID), DeviceID: p.Plan.DeviceID, Plan: p, RequestID: requestID, Digest: digest, State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano), Items: []GitItem{}}
		for _, t := range p.Targets {
			batch.Items = append(batch.Items, GitItem{EntityID: t.Repository.ID, State: "pending"})
		}
		if e = s.saveGit(root, batch); e != nil {
			return e
		}
		created = true
		return nil
	})
	if e != nil || !created {
		return batch, e
	}
	return s.runGitBatch(ctx, batch)
}
