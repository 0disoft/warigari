package storage

import (
	"context"
	"os"
	"path/filepath"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func (s *Store) GitOperations(ctx context.Context, id, action string) ([]GitBatch, error) {
	result := []GitBatch{}
	e := s.locked(ctx, action != "list" && action != "show", func(root *os.Root) error {
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if id != "" && b.ID != id {
				continue
			}
			if action == "list" || action == "show" {
				if err := s.observeGitBatch(root, &b); err != nil {
					return err
				}
				result = append(result, b)
				continue
			}
			if action == "cancel" && (b.State == "running" || b.State == "interrupted") {
				b.Cancel = true
				lock := s.batchLock(b.ID)
				ok, e := lock.TryLock()
				if e != nil {
					return e
				}
				if ok {
					for i := range b.Items {
						if b.Items[i].State == "running" || b.Items[i].State == "pending" {
							b.Items[i].State = "interrupted"
							b.Items[i].Error = gitProblem(domain.Fail("INTERRUPTED", "The process ended with an uncertain outcome. Inspect before retrying."))
						}
					}
					b.State = "cancelled"
					now := time.Now().UTC().Format(time.RFC3339Nano)
					b.Finished = &now
					_ = lock.Close()
				}
				if _, e = s.reconcileClone(root, &b); e != nil {
					return e
				}
				if e = s.saveGit(root, b); e != nil {
					return e
				}
			}
			if b.State == "running" {
				lock := s.batchLock(b.ID)
				ok, _ := lock.TryLock()
				if ok {
					b.State = "interrupted"
					_ = lock.Close()
				}
			}
			result = append(result, b)
		}
		return nil
	})
	return result, e
}

// observeGitBatch reconciles only already-published work while holding the
// store lock. It never starts Git transport or replays an interrupted item.
func (s *Store) observeGitBatch(root *os.Root, batch *GitBatch) error {
	lock := s.batchLock(batch.ID)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return err
	}
	defer lock.Close()
	changed, err := s.reconcileClone(root, batch)
	if err != nil {
		return err
	}
	if state := gitBatchOutcome(batch.Items); state != "interrupted" && (batch.State != state || batch.Finished == nil) {
		batch.State = state
		if batch.Finished == nil {
			now := time.Now().UTC().Format(time.RFC3339Nano)
			batch.Finished = &now
		}
		changed = true
	}
	if changed {
		if err := s.saveGit(root, *batch); err != nil {
			return err
		}
	}
	if batch.State == "running" {
		batch.State = "interrupted"
	}
	return nil
}
func (s *Store) reconcileClone(data *os.Root, b *GitBatch) (bool, error) {
	if b.Plan.Command != "repo.clone" {
		return false, nil
	}
	needsReconciliation := false
	for _, item := range b.Items {
		needsReconciliation = needsReconciliation || (item.StageIdentity != "" && !item.Published)
	}
	if !needsReconciliation {
		return false, nil
	}
	root, e := openGitCloneRoot(*b)
	if e != nil {
		return false, e
	}
	if root == nil {
		return false, nil
	}
	defer root.Close()
	rootID, e := fileops.ID(root, ".")
	if e != nil || rootID != b.Plan.RootIdentity {
		return false, domain.Fail("PLAN_STALE", "The original clone workspace root is unavailable.")
	}
	changed := false
	for i, item := range b.Items {
		if item.StageIdentity == "" || item.Published {
			continue
		}
		t := b.Plan.Targets[i]
		actual, e := fileops.ID(root, t.Path)
		if e != nil {
			continue
		}
		stage := cloneStagePath(b.ID, t.Repository.ID)
		if folders := cloneParentSuffix(t, item.ParentStageIdentities); len(folders) > 0 {
			if stagedID, err := fileops.ID(root, wrappedClonePath(stage, folders[0], t.Path)); err == nil && stagedID == item.StageIdentity {
				continue
			}
		}
		stageID, stageErr := fileops.ID(root, stage)
		if stageErr != nil || stageID != item.StageIdentity {
			// Older operations staged each repository under its full operation ID.
			stageID, stageErr = fileops.ID(root, cloneStages+"/"+b.ID+"/"+t.Repository.ID)
		}
		if stageErr == nil && stageID == item.StageIdentity {
			continue
		}
		if actual != item.StageIdentity {
			return false, domain.Fail("PATH_CONFLICT", "The clone destination is occupied by another directory; staged data was preserved.")
		}
		observed, e := discovery.Observe(context.Background(), root, t.Path)
		if e != nil || !observedRemoteMatches(observed, t.Repository, t.GitLab) {
			return false, domain.Fail("BINDING_AMBIGUOUS", "The interrupted published clone cannot be verified.")
		}
		if revision := argString(b.Plan.Arguments, "checkoutRevision"); revision != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := s.verifyRestoredRevision(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), revision)
			cancel()
			if err != nil {
				return false, err
			}
		}
		if branch := argString(b.Plan.Arguments, "branch"); branch != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := s.verifyCloneBranch(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), branch)
			cancel()
			if err != nil {
				return false, err
			}
		}
		view, e := s.loadBase(data, true)
		if e != nil {
			return false, e
		}
		workspace, _ := view.Snapshot.Find(b.Plan.Plan.WorkspaceID)
		if e = checkRegisteredCloneSource(data, workspace, b.Plan, t); e != nil {
			return false, e
		}
		if e = verifyPublishedCloneParents(root, t, item.ParentStageIdentities); e != nil {
			return false, e
		}
		if e = s.bindCloned(data, view, *b, t, item); e != nil {
			return false, e
		}
		b.Items[i].Published = true
		b.Items[i].State = "succeeded"
		b.Items[i].Error = nil
		changed = true
	}
	return changed, nil
}
func (s *Store) GitRetry(ctx context.Context, id string, ids []string, request, digest string, persist bool) (GitPlan, error) {
	batches, e := s.GitOperations(ctx, id, "show")
	if e != nil {
		return GitPlan{}, e
	}
	if len(batches) != 1 {
		return GitPlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
	}
	b := batches[0]
	if b.Plan.Offline {
		return GitPlan{}, domain.Fail("PLAN_BLOCKED", "Use transfer resume with the original package.")
	}
	if b.State == "running" || b.State == "interrupted" {
		return GitPlan{}, domain.Fail("STATE_LOCKED", "Stop the original operation before planning an explicit retry.")
	}
	if len(ids) == 0 {
		return GitPlan{}, domain.Fail("INVALID_ARGUMENT", "Select failed, cancelled, or interrupted repository IDs explicitly.")
	}
	for _, id := range ids {
		allowed := false
		for _, item := range b.Items {
			if item.EntityID == id && item.State != "succeeded" {
				allowed = true
			}
		}
		if !allowed {
			return GitPlan{}, domain.Fail("INVALID_ARGUMENT", "Retry cannot include successful or unselected items.")
		}
	}
	args := map[string]any{"repositoryIds": ids}
	if argString(b.Plan.Arguments, "checkoutRevision") != "" || argString(b.Plan.Arguments, "expectedRemote") != "" ||
		argString(b.Plan.Arguments, "branch") != "" {
		args = domain.Clone(b.Plan.Arguments)
	}
	if len(b.Items) == 1 && (b.Plan.Arguments["github"] != nil || b.Plan.Arguments["gitlab"] != nil) {
		args = domain.Clone(b.Plan.Arguments)
	}
	if args["github"] != nil || args["gitlab"] != nil {
		var result GitPlan
		e := s.locked(ctx, persist, func(root *os.Root) error {
			if e := s.guardOperations(root); e != nil {
				return e
			}
			plans, e := s.gitPlans(root)
			if e != nil {
				return e
			}
			for _, p := range plans {
				if p.RequestID == request {
					if p.Digest != digest {
						return domain.Fail("REQUEST_ID_REUSED", "This retry ID has another body.")
					}
					result = p
					return nil
				}
			}
			view, e := s.load(root, true)
			if e != nil {
				return e
			}
			seed := domain.Clone(b.Plan)
			seed.Plan.ID = domain.ID("plan")
			seed.Plan.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			result, e = s.makeGitPlan(ctx, view, Change{Command: b.Plan.Command, WorkspaceID: b.Plan.Plan.WorkspaceID, RequestID: request, RequestDigest: digest, Arguments: args}, &seed)
			if e != nil {
				return e
			}
			if persist {
				raw, _ := domain.Encode(result)
				return atomic(root, "git-plans/"+result.Plan.ID+".json", raw)
			}
			return nil
		})
		return result, e
	}
	return s.GitPrepare(ctx, Change{Command: b.Plan.Command, WorkspaceID: b.Plan.Plan.WorkspaceID, RequestID: request, RequestDigest: digest, Arguments: args}, persist)
}
func (s *Store) GitCancelPlan(ctx context.Context, id string) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		plans, e := s.gitPlans(root)
		if e != nil {
			return e
		}
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if b.Plan.Plan.ID == id {
				return domain.Fail("PLAN_BLOCKED", "This plan has execution evidence; stop the operation instead.")
			}
		}
		for _, p := range plans {
			if p.Plan.ID == id {
				p.Plan.State = "cancelled"
				raw, _ := domain.Encode(p)
				return atomic(root, "git-plans/"+id+".json", raw)
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "Git plan not found.")
	})
}
