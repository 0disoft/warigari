package storage

import (
	"context"
	"slices"
	syncatomic "sync/atomic"
	"warigari/internal/domain"
)

const setupProjectLimit = 2048

type setupPackKey struct{}

type SetupBatch struct {
	Revision  string   `json:"profileRevision,omitempty"`
	Operation string   `json:"operationId,omitempty"`
	Profile   string   `json:"profileId,omitempty"`
	IDs       []string `json:"repositoryIds"`
	Plan      string   `json:"planId,omitempty"`
	State     string   `json:"state"`
	Done      int      `json:"done"`
	Failed    int      `json:"failed"`
	Waiting   int      `json:"waiting"`
}
type setupClone struct {
	change Change
	plan   GitPlan
	index  int
}

// The saved selection API orders by ID. Setup preserves the caller's order
// across review pages and never expands an individual Git plan.
func (s *Store) setupNext(ctx context.Context, ws string, ids []string) (RestoreNext, error) {
	var out RestoreNext
	out.Review.Checkouts = map[string][]SavedRestoreCheckout{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return out, domain.Fail("INVALID_ARGUMENT", "Choose distinct projects.")
		}
		seen[id] = true
	}
	for page := range slices.Chunk(ids, restoreSelectionLimit) {
		next, err := s.NextRestoreActions(ctx, ws, "", page)
		if err != nil {
			return out, err
		}
		view := next.Review
		if out.Review.CatalogRevision != "" && (view.CatalogRevision != out.Review.CatalogRevision || view.LocalRevision != out.Review.LocalRevision) {
			return out, domain.Fail("PLAN_STALE", "The setup selection changed between pages.")
		}
		out.Review.CatalogRevision, out.Review.LocalRevision = view.CatalogRevision, view.LocalRevision
		if view.ScanComplete != nil && (out.Review.ScanComplete == nil || !*view.ScanComplete) {
			out.Review.ScanComplete = view.ScanComplete
		}
		positions := map[string]int{}
		for i, item := range view.Projects {
			positions[item.ID] = i
		}
		for _, id := range page {
			i, ok := positions[id]
			if !ok {
				return out, domain.Fail("PLAN_STALE", "A project is missing from restore review.")
			}
			row := view.Projects[i]
			if row.CheckoutGroup != "" {
				out.Review.Checkouts[row.CheckoutGroup] = view.Checkouts[row.CheckoutGroup]
			}
			out.Review.Projects = append(out.Review.Projects, row)
			out.Actions = append(out.Actions, next.Actions[i])
		}
	}
	return out, nil
}

func setupBatches(items []SetupItem, previous []SetupBatch) []SetupBatch {
	failed := map[string]bool{}
	for _, old := range previous {
		if old.State == "failed" {
			for _, id := range old.IDs {
				failed[id] = true
			}
		}
	}
	var result []SetupBatch
	for chunk := range slices.Chunk(items, gitPlanTargetLimit) {
		batch := SetupBatch{State: "waiting"}
		for _, item := range chunk {
			batch.IDs = append(batch.IDs, item.ID)
			switch {
			case item.Action == "connected" || item.Action == "reuse":
				batch.Done++
			case failed[item.ID] && item.Action == "preview-clone":
				batch.Failed++
			default:
				batch.Waiting++
			}
		}
		if batch.Done == len(chunk) {
			batch.State = "complete"
		} else if batch.Failed > 0 {
			batch.State = "failed"
		}
		if i := len(result); i < len(previous) && slices.Equal(previous[i].IDs, batch.IDs) {
			batch.Plan = previous[i].Plan
			if batch.Failed > 0 {
				batch.Operation = previous[i].Operation
			}
		}
		result = append(result, batch)
	}
	return result
}

func (s *Store) reviewSetupClones(ctx context.Context, r *SetupReport) (string, error) {
	limit, err := networkLimit(r.NetworkLimit)
	if err != nil {
		return "", err
	}
	var evidence []string
	for i, group := range r.Batches {
		var ids []string
		for j := range group.IDs {
			item := &r.Items[i*gitPlanTargetLimit+j]
			if item.Action == "preview-clone" {
				ids = append(ids, item.ID)
				item.Action = "clone"
			}
		}
		if len(ids) == 0 {
			continue
		}
		c := Change{Command: "repo.clone", WorkspaceID: r.Workspace, RequestID: domain.ID("req"), Arguments: map[string]any{"repositoryIds": ids, "concurrency": limit}}
		c.RequestDigest = domain.Hash(c.Arguments)
		plan, err := s.GitPrepare(ctx, c, false)
		if err != nil {
			return "", err
		}
		if plan.Plan.State != "ready" {
			return "", nil
		}
		r.clones = append(r.clones, setupClone{c, plan, i})
		evidence = append(evidence, setupTargets(plan))
	}
	if len(evidence) == 0 {
		return "", nil
	}
	return domain.Hash(evidence), nil
}

// Publishing earlier groups may bind a parent category. Accept only those
// newly verified parent paths. Keep all other target evidence pinned.
func matchesSetupClone(prior, current GitPlan, created map[string]bool) bool {
	if current.Plan.State != "ready" || len(prior.Targets) != len(current.Targets) {
		return false
	}
	if created != nil {
		prior.Plan.LocalRevision = current.Plan.LocalRevision
		prior.Targets = slices.Clone(prior.Targets)
		for i, t := range prior.Targets {
			if len(t.CreateParents) == 0 {
				continue
			}
			var remaining []string
			for _, parent := range t.CreateParents {
				if !created[parent] {
					remaining = append(remaining, parent)
				}
			}
			if len(remaining) < len(t.CreateParents) && slices.Equal(remaining, current.Targets[i].CreateParents) {
				prior.Targets[i].CreateParents = current.Targets[i].CreateParents
				prior.Targets[i].ParentIdentity = current.Targets[i].ParentIdentity
			}
		}
	}
	return setupTargets(prior) == setupTargets(current)
}

func (s *Store) applySetupClones(ctx context.Context, r *SetupReport) error {
	var partial error
	var created map[string]bool
	for _, clone := range r.clones {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := clone.change
		p, err := s.GitPrepare(ctx, c, true)
		if err != nil {
			return err
		}
		if !matchesSetupClone(clone.plan, p, created) {
			return domain.Fail("PLAN_STALE", "Clone targets changed. Review remaining projects.")
		}
		b := &r.Batches[clone.index]
		b.State, b.Plan, b.Failed, b.Operation = "running", p.Plan.ID, 0, ""
		b.Waiting = len(b.IDs) - b.Done
		r.Plans = append(r.Plans, b.Plan)
		if err := s.saveSetup(ctx, r.SetupRecord); err != nil {
			return err
		}
		var transferred syncatomic.Int64
		batch, workErr := s.GitApply(context.WithValue(ctx, setupPackKey{}, &transferred), p, c.RequestID, c.RequestDigest)
		r.PackBytes += transferred.Load()
		*b = finishSetupBatch(*b, batch.Items, len(p.Targets), workErr)
		if b.Failed > 0 && batch.ID != "" {
			b.Operation = batch.ID
		}
		if err := s.saveSetup(ctx, r.SetupRecord); err != nil {
			return err
		}
		if workErr != nil {
			return workErr
		}
		if b.Failed != 0 {
			partial = domain.Fail("PARTIAL_FAILURE", "Review failed clone groups and resume remaining projects.")
			if !r.ContinueIndependent || !canContinueSetup(batch, len(p.Targets)) {
				return partial
			}
		}
		if created == nil {
			created = map[string]bool{}
		}
		for i, target := range p.Targets {
			if i >= len(batch.Items) || batch.Items[i].State != "succeeded" || batch.Items[i].EntityID != target.Repository.ID {
				continue
			}
			for _, path := range target.CreateParents {
				created[path] = true
			}
		}

	}
	return partial
}

// Only a finalized item failure is eligible. Cancellation and stale evidence stop the run.
func canContinueSetup(batch GitBatch, expected int) bool {
	if batch.Cancel || len(batch.Items) != expected || expected == 0 {
		return false
	}
	if batch.State != "failed" && batch.State != "partially-succeeded" {
		return false
	}
	for _, item := range batch.Items {
		if item.State == "succeeded" {
			continue
		}
		if item.State != "failed" || item.Error == nil || item.Error.Code != "GIT_FAILED" {
			return false
		}
	}
	return true
}

func finishSetupBatch(b SetupBatch, items []GitItem, attempted int, workErr error) SetupBatch {
	succeeded := 0
	for _, item := range items {
		if item.State == "succeeded" {
			succeeded++
		}
	}
	b.Done += succeeded
	b.Failed = attempted - succeeded
	b.Waiting = len(b.IDs) - b.Done - b.Failed
	b.State = "complete"
	if workErr != nil || b.Failed != 0 {
		b.State = "failed"
	} else if b.Waiting > 0 {
		b.State = "waiting"
	}
	return b
}
