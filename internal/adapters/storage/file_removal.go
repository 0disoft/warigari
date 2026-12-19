package storage

import (
	"context"
	"os"
	"sort"
	"strings"

	"warigari/internal/domain"
)

func (draft *FileDraft) selectRemoval(tw *domain.Workspace, tl *domain.LocalWorkspace, desired map[string]string, wholeWorkspace bool) (map[string]bool, error) {
	removed := make(map[string]bool)
	remove := func(id string) {
		if !removed[id] {
			removed[id] = true
			draft.Removed = append(draft.Removed, id)
		}
	}
	if wholeWorkspace {
		for _, c := range tw.Categories {
			remove(c.ID)
		}
		for _, r := range tw.Repositories {
			remove(r.ID)
		}
		for _, b := range tl.Bindings {
			remove(b.EntityID)
		}
		draft.SelectedID = ""
	} else {
		original, exists := desired[draft.SelectedID]
		if !exists {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "The selected entity was not found.")
		}
		for id, p := range desired {
			if under(p, original) {
				remove(id)
			}
		}
	}
	return removed, nil
}

func hasSelectedAncestor(actualPath string, selectedPaths map[string]bool) bool {
	for {
		slash := strings.LastIndexByte(actualPath, '/')
		if slash < 0 {
			return false
		}
		actualPath = actualPath[:slash]
		if selectedPaths[actualPath] {
			return true
		}
	}
}

func (s *Store) planQuarantine(ctx context.Context, data, fsRoot *os.Root, w *domain.Workspace, local *domain.LocalWorkspace, draft *FileDraft, removed map[string]bool, ack bool) error {
	var conflict error

	selectedPaths := make(map[string]bool)
	for _, b := range local.Bindings {
		if removed[b.EntityID] {
			selectedPaths[b.ActualPath] = true
		}
	}
	tops := []domain.Binding{}
	for _, b := range local.Bindings {
		if removed[b.EntityID] && !hasSelectedAncestor(b.ActualPath, selectedPaths) {
			tops = append(tops, b)
		}
	}
	sort.Slice(tops, func(i, j int) bool { return tops[i].ActualPath < tops[j].ActualPath })
	for _, b := range tops {
		for _, other := range local.Bindings {
			if under(other.ActualPath, b.ActualPath) && !removed[other.EntityID] {
				conflict = domain.Fail("BINDING_AMBIGUOUS", "The selected subtree contains another entity's actual binding.")
			}
		}
		if conflict == nil {
			if e := s.verifyBoundTree(ctx, data, fsRoot, *w, *local, b.ActualPath); e != nil {
				conflict = e
				continue
			}
			step, e := s.observeMove(ctx, fsRoot, draft, b.EntityID, b.ActualPath, ".warigari/trash/"+draft.OperationID+"/"+b.EntityID, "quarantine", ack)
			if e != nil {
				conflict = e
			} else {
				draft.Steps = append(draft.Steps, step)
			}
		}
	}

	return conflict
}

func removePlannedEntities(tw *domain.Workspace, tl *domain.LocalWorkspace, removed map[string]bool) {
	categories := []domain.Category{}
	for _, c := range tw.Categories {
		if !removed[c.ID] {
			categories = append(categories, c)
		}
	}
	tw.Categories = categories
	repositories := []domain.Repository{}
	for _, r := range tw.Repositories {
		if !removed[r.ID] {
			repositories = append(repositories, r)
		}
	}
	tw.Repositories = repositories
	kept := []domain.Binding{}
	for _, b := range tl.Bindings {
		if !removed[b.EntityID] {
			kept = append(kept, b)
		}
	}
	tl.Bindings = kept
}

func removePlannedWorkspace(target *domain.Snapshot, workspaceID string) {
	ws := []domain.Workspace{}
	ls := []domain.LocalWorkspace{}
	for _, item := range target.Catalog.Workspaces {
		if item.ID != workspaceID {
			ws = append(ws, item)
		}
	}
	for _, item := range target.Local.Workspaces {
		if item.WorkspaceID != workspaceID {
			ls = append(ls, item)
		}
	}
	target.Catalog.Workspaces = ws
	target.Local.Workspaces = ls
	if target.Local.ActiveID != nil && *target.Local.ActiveID == workspaceID {
		target.Local.ActiveID = nil
		if len(ls) > 0 {
			value := ls[0].WorkspaceID
			target.Local.ActiveID = &value
		}
	}
}
