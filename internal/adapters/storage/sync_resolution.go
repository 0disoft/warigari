package storage

import (
	"context"
	"os"
	"time"
	"warigari/internal/domain"
)

func (p SyncPlan) compareCatalog(v *domain.Validator) (domain.Catalog, []domain.MergeConflict, error) {
	if migrating, _ := p.Arguments["migrateCatalog"].(bool); migrating {
		target, err := p.migrationTarget(v)
		return target, []domain.MergeConflict{}, err
	}
	base := domain.EmptyCatalog()
	if p.Before.SyncBase != nil {
		base = *p.Before.SyncBase
	} else {
		base.Version = p.Before.Catalog.Version
	}
	if !p.RemotePresent {
		p.Remote.Version = p.Before.Catalog.Version
	}
	return domain.MergeCatalog(base, p.Before.Catalog, p.Remote, p.Decisions, v)
}

func (p SyncPlan) migrationTarget(v *domain.Validator) (domain.Catalog, error) {
	if len(p.Decisions) != 0 {
		return domain.Catalog{}, domain.Fail("INVALID_ARGUMENT", "A catalog migration does not accept merge decisions.")
	}
	before := p.Before.Catalog
	base := p.Before.SyncBase
	if before.Version != 1 || !p.RemotePresent || (base != nil && domain.Hash(base.Canonical()) != p.Before.CatalogRevision()) {
		return domain.Catalog{}, domain.Fail("PLAN_BLOCKED", "Finish ordinary catalog synchronization before reviewing a migration.")
	}
	if p.Command == "sync.download" && p.Remote.Version == 2 && (base != nil || len(before.Workspaces) == 0) {
		return p.Remote.Canonical(), nil
	}
	if p.Command != "sync.upload" || base == nil || p.Remote.Version != 1 || p.Configuration.RemoteRevision == nil ||
		*p.Configuration.RemoteRevision != "git:"+p.RemoteHead || domain.Hash(p.Remote.Canonical()) != p.Before.CatalogRevision() {
		return domain.Catalog{}, domain.Fail("PLAN_BLOCKED", "Upload migration requires the exact accepted version 1 catalog commit.")
	}
	workspaces := catalogGitLabWorkspaces(before)
	shared := map[string]string{}
	for _, entry := range p.LegacyGitLab {
		if workspaces[entry.RepositoryID] == entry.WorkspaceID {
			shared[entry.RepositoryID] = entry.Project
		}
	}
	target := domain.UpgradeCatalog(before, shared)
	return target, v.CheckTyped("catalog", target, nil)
}

func (s *Store) SyncResolve(ctx context.Context, id, request, digest string, resolutions []map[string]any, persist bool) (SyncPlan, error) {
	var result SyncPlan
	e := s.locked(ctx, persist, func(root *os.Root) error {
		if e := s.guardOperations(root); e != nil {
			return e
		}
		view, e := s.syncView(root, persist)
		if e != nil {
			return e
		}
		plans, e := s.syncPlans(root)
		if e != nil {
			return e
		}
		for _, p := range plans {
			if p.RequestID == request {
				if p.Digest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This resolution request has another body.")
				}
				result = p
				return nil
			}
		}
		for _, p := range plans {
			if p.ID != id {
				continue
			}
			if p.State != "blocked" {
				return domain.Fail("PLAN_BLOCKED", "Only a blocked synchronization comparison can be resolved.")
			}
			if p.Before.CatalogRevision() != view.Snapshot.CatalogRevision() || p.Before.Local.Revision != view.Snapshot.Local.Revision {
				return domain.Fail("PLAN_STALE", "Local state changed. Fetch a new comparison.")
			}
			p.ID = domain.ID("plan")
			p.Created = time.Now().UTC().Format(time.RFC3339Nano)
			p.RequestID = request
			p.Digest = digest
			for _, r := range resolutions {
				conflictID := argString(r, "conflictId")
				found := false
				for _, conflict := range p.Conflicts {
					found = found || conflict.ID == conflictID
				}
				if !found {
					return domain.Fail("INVALID_ARGUMENT", "The selected conflict is not in this comparison.")
				}
				p.Decisions[conflictID] = argString(r, "choice")
			}
			p.Target, p.Conflicts, e = p.compareCatalog(s.Validator)
			if e != nil {
				return e
			}
			p.State = "ready"
			if len(p.Conflicts) > 0 {
				p.State = "blocked"
			}
			if e := validateCatalogGitLabPlan(p); e != nil {
				return e
			}
			result = p
			if persist {
				return s.saveSyncPlan(root, p)
			}
			return nil
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The sync plan was not found.")
	})
	return result, e
}
