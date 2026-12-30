package storage

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"warigari/internal/domain"
)

type UpdateReview struct {
	CheckedAt string         `json:"checkedAt"`
	Reasons   []ReviewReason `json:"reasons"`
	Remaining []string       `json:"remaining"`
}
type ReviewReason struct {
	Code  string   `json:"code"`
	Stage string   `json:"stage"`
	IDs   []string `json:"repositoryIds"`
}

func (d *UpdateReview) add(stage, code string, ids []string) {
	if len(ids) > 0 {
		d.Reasons = append(d.Reasons, ReviewReason{code, stage, slices.Clone(ids)})
	}
}

// This comparison never refreshes the catalog or runs Git. Only the captured
// selection can become eligible, even when a new catalog adds repositories.
func selectionReasons(i updateIntent, f UpdateFlow, rt UpdateRuntime, revision, accepted string) []ReviewReason {
	d := UpdateReview{}
	all := slices.Sorted(maps.Keys(i.Targets))
	if i.restarted(rt) {
		d.add("selection", "restart", all)
	}
	if f.PolicyChanged {
		d.add("selection", "policy", all)
	}
	if f.ConnectionChanged {
		d.add("selection", "connection", all)
	}
	d.add("selection", "removed", f.Removed)
	d.add("selection", "excluded", f.Excluded)
	d.add("selection", "placement", f.Changed)
	if i.CatalogRevision == "" || revision != i.CatalogRevision {
		d.add("selection", "added", f.Added)
	}
	if (i.CatalogRevision != "" && revision != i.CatalogRevision) || accepted != i.AcceptedSHA {
		d.add("selection", "catalog", all)
	}
	return d.Reasons
}

func checkoutReason(row UpdateRow, t GitTarget, tip string) string {
	switch {
	case t.Error != nil || t.Status.Error != nil:
		return "unavailable"
	case t.Status.Dirty:
		return "dirty"
	case t.Status.Incoming != nil && t.Status.Outgoing != nil && *t.Status.Incoming > 0 && *t.Status.Outgoing > 0:
		return "diverged"
	case row.Path != t.Path:
		return "placement"
	case row.Head != t.Status.Head || domain.Hash(row.Branch) != domain.Hash(t.Status.Branch):
		return "checkout"
	case domain.Hash(row.Upstream) != domain.Hash(t.Status.Upstream) || tip != row.Target:
		return "upstream"
	}
	return ""
}

// Preview and apply compare the same local observations. GitApply still
// revalidates under its own lock and checks the reviewed tip during pull.
func (s *Store) reviewGroup(ctx context.Context, r WorkspaceUpdate, rows map[string]*UpdateRow, g updateGroup) (GitPlan, []ReviewReason, error) {
	for _, id := range g.IDs {
		if row := rows[id]; row == nil || row.State != "ready" || row.Target == "" {
			return GitPlan{}, nil, domain.Fail("PLAN_BLOCKED", "Missing reviewed update target.")
		}
	}
	p, err := s.updatePlan(ctx, r.Workspace, "repo.pull", g.IDs, g.PlanID, r.Concurrency)
	if err != nil {
		return p, nil, err
	}
	d := UpdateReview{}
	for _, t := range p.Targets {
		id := t.Repository.ID
		if rows[id] == nil {
			return p, nil, domain.Fail("PLAN_BLOCKED", "Unexpected checkout in the saved plan.")
		}
		var tip []byte
		if t.Error == nil && t.Status.Error == nil && t.Status.Upstream != nil {
			tip, err = s.gitClient().Git(ctx, filepath.Join(p.Root, t.Path), "rev-parse", "--verify", "@{upstream}^{commit}")
			if ctx.Err() != nil {
				return p, nil, ctx.Err()
			}
			if err != nil {
				d.add("checkout", "unavailable", []string{id})
				continue
			}
		}
		if code := checkoutReason(*rows[id], t, string(tip)); code != "" {
			d.add("checkout", code, []string{id})
		}
	}
	if len(d.Reasons) == 0 && gitFingerprint(p) != g.Fingerprint {
		d.add("checkout", "fingerprint", g.IDs)
	}
	return p, d.Reasons, nil
}

// A report inspection is local only. Never hold the metadata lock across Git.
func (s *Store) ReviewUpdate(ctx context.Context, ws, plan string) (UpdateFlow, error) {
	if plan == "" {
		f, err := s.UpdateFlow(ctx, ws, "")
		if err != nil || f.State != "planned" || f.PlanID == "" {
			return f, err
		}
		plan = f.PlanID
		current, err := s.reviewSaved(ctx, ws, plan)
		if err != nil {
			return UpdateFlow{}, err
		}
		if current.ID != f.ID {
			return UpdateFlow{}, domain.Fail("PLAN_STALE", "The current update changed. Reload the report.")
		}
		if current.State == "planned" && len(current.Details.Remaining) > 0 {
			current.Review = f.Review
		}
		return current, nil
	}
	return s.reviewSaved(ctx, ws, plan)
}

func (s *Store) reviewSaved(ctx context.Context, ws, plan string) (UpdateFlow, error) {
	j, err := s.loadUpdate(ctx, ws, plan)
	if err != nil {
		return UpdateFlow{}, err
	}
	if err = s.recoverUpdateGroups(ctx, &j); err != nil {
		return UpdateFlow{}, err
	}
	f, err := s.describeUpdate(ctx, ws, plan, j, nil)
	if err != nil || j.Report.State != "planned" || j.Intent == nil {
		return f, err
	}
	d := f.Details
	if j.Retired {
		d.add("journal", "retired", slices.Sorted(maps.Keys(j.Intent.Targets)))
	} else {
		remaining, err := remainingTargets(j)
		if err != nil {
			return UpdateFlow{}, err
		}
		for _, id := range f.Selected {
			if remaining[id] {
				d.Remaining = append(d.Remaining, id)
			}
		}
		if len(d.Reasons) == 0 {
			rows := j.Report.indexRows()
			for _, g := range j.Groups {
				_, reasons, err := s.reviewGroup(ctx, j.Report, rows, g)
				if err != nil {
					return UpdateFlow{}, err
				}
				d.Reasons = append(d.Reasons, reasons...)
			}
		}
	}
	d.CheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	f.RequiresReview = len(d.Reasons) > 0
	if f.RequiresReview && f.Names == nil {
		f.Names = maps.Clone(j.Intent.Names)
	}
	return f, nil
}

func staleReview(r ReviewReason) error {
	return domain.Fail("PLAN_STALE", "Update review required ("+r.Stage+"/"+r.Code+"). Check repository "+r.IDs[0]+" and review the remaining projects.")
}
