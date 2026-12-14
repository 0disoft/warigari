package storage

import (
	"os"
	"sort"
	"warigari/internal/domain"
)

func (s *Store) orphanSource(root *os.Root, local domain.LocalWorkspace, id string) (*domain.Workspace, error) {
	ops, e := s.syncOperations(root)
	if e != nil {
		return nil, e
	}
	sort.Slice(ops, func(i, j int) bool { return domain.CompareTimestamps(ops[i].Started, ops[j].Started) > 0 })
	current := binding(&local, id)
	for _, op := range ops {
		w, before := op.Plan.Before.Find(local.WorkspaceID)
		if w == nil || before == nil || before.Root != local.Root || current == nil {
			continue
		}
		old := binding(before, id)
		if old == nil || old.DirectoryIdentity == nil || current.DirectoryIdentity == nil || *old.DirectoryIdentity != *current.DirectoryIdentity {
			continue
		}
		if editCategory(w, id) != nil || editRepo(w, id) != nil {
			copy := (domain.Catalog{Workspaces: []domain.Workspace{*w}}).Canonical().Workspaces[0]
			return &copy, nil
		}
	}
	return nil, domain.Fail("RESOURCE_NOT_FOUND", "Original orphan metadata is unavailable. Preserve the folder and inspect synchronization history before removal.")
}
func restoreOrphanCatalog(base domain.Snapshot, w domain.Workspace) domain.Snapshot {
	base = domain.Clone(base)
	for i, entry := range base.Catalog.Workspaces {
		if entry.ID == w.ID {
			base.Catalog.Workspaces[i] = w
			return base
		}
	}
	base.Catalog.Workspaces = append(base.Catalog.Workspaces, w)
	return base
}
