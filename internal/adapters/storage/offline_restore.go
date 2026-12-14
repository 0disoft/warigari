package storage

import (
	"context"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

type offlineSeedKey struct{}
type OfflineRow struct {
	PinnedRestoreRow
	Job     string             `json:"jobId,omitempty"`
	Problem *domain.Diagnostic `json:"problem,omitempty"`
}
type OfflineRestore struct {
	Review    string       `json:"review"`
	Workspace string       `json:"workspaceId"`
	Root      string       `json:"root"`
	Projects  []OfflineRow `json:"projects"`
}
type OfflineApply func(ctx context.Context, workspace, plan string) (string, error)

// Resume derives remaining work from verified bindings, never from an old success flag.
func (s *Store) RestoreOffline(ctx context.Context, p OfflinePackage, review string, apply OfflineApply) (OfflineRestore, error) {
	r := OfflineRestore{Workspace: p.WorkspaceID}
	view, err := s.Load(ctx)
	if err != nil {
		return r, err
	}
	_, local := view.Snapshot.Find(p.WorkspaceID)
	if local == nil || local.Root == "" {
		return r, domain.Fail("PLAN_BLOCKED", "Import the workspace and attach its local root first.")
	}
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return r, err
	}
	defer root.Close()
	rootID, err := fileops.ID(root, ".")
	if err != nil {
		return r, err
	}
	r.Root = root.Name()
	rows, err := s.ReviewPinnedRestore(ctx, p.WorkspaceID, p.Pins)
	if err != nil {
		return r, err
	}
	for _, row := range rows {
		r.Projects = append(r.Projects, OfflineRow{PinnedRestoreRow: row})
	}
	r.Review = domain.Hash([]any{p.Review, view.Digest, rootID, r})
	if review == "" {
		return r, nil
	}
	if review != r.Review {
		return r, domain.Fail("PLAN_STALE", "Review the current transfer destinations again.")
	}
	for i := range r.Projects {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		row := &r.Projects[i]
		if row.Action != "clone" {
			continue
		}
		seed := p.seeds[row.Remote+"@"+row.Revision]
		if seed == "" {
			return r, offlineInvalid()
		}
		itemCtx := context.WithValue(ctx, offlineSeedKey{}, seed)
		args := map[string]any{"repositoryIds": []string{row.RepositoryID}, "checkoutRevision": row.Revision, "expectedRemote": row.Remote}
		if row.SourceID != "" {
			args["expectedSourceId"] = row.SourceID
		}
		change := Change{Command: "repo.clone", WorkspaceID: p.WorkspaceID, RequestID: domain.ID("req"), RequestDigest: domain.Hash(args), Arguments: args}
		plan, e := s.GitPrepare(itemCtx, change, true)
		if e == nil && (plan.Plan.State != "ready" || plan.RootIdentity != rootID || plan.Root != r.Root || plan.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || len(plan.Targets) != 1 || plan.Targets[0].Path != row.Path || plan.Targets[0].Error != nil) {
			e = domain.Fail("PLAN_STALE", "The reviewed offline destination changed.")
		}
		if e == nil {
			row.Job, e = apply(itemCtx, p.WorkspaceID, plan.Plan.ID)
		}
		if e != nil {
			row.Action = "failed"
			row.Problem = gitProblem(e)
		} else {
			row.Action = "restored"
		}
	}
	return r, nil
}
