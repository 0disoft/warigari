package storage

import (
	"errors"
	"os"
	"slices"
	"strings"
	"warigari/internal/domain"
)

// applyQuarantineCheckpoint handles independent quarantine roots in one pass.
func applyQuarantineCheckpoint(local, baseLocal *domain.LocalWorkspace, removed []string, steps []FileStep) bool {
	if len(steps) == 0 {
		return true
	}
	for _, step := range steps {
		if step.Kind != "quarantine" {
			return false
		}
	}
	roots := make(map[string]bool, len(steps))
	for _, step := range steps {
		roots[step.From] = roots[step.From] || step.Done
	}
	kept := local.Bindings[:0]
	for _, b := range local.Bindings {
		if _, moved := quarantinePathState(b.ActualPath, roots); !moved {
			kept = append(kept, b)
		}
	}
	local.Bindings = kept
	if baseLocal != nil {
		selected := make(map[string]bool, len(removed))
		for _, id := range removed {
			selected[id] = true
		}
		for _, b := range baseLocal.Bindings {
			if !selected[b.EntityID] {
				continue
			}
			if covered, moved := quarantinePathState(b.ActualPath, roots); covered && !moved {
				b.Orphaned = true
				b.AppliedRevision = nil
				local.Bindings = append(local.Bindings, b)
			}
		}
	}
	return true
}

func quarantinePathState(actual string, roots map[string]bool) (covered, moved bool) {
	for {
		if done, exists := roots[actual]; exists {
			covered = true
			if done {
				return true, true
			}
		}
		separator := strings.LastIndexByte(actual, '/')
		if separator < 0 {
			return covered, false
		}
		actual = actual[:separator]
	}
}

func applyFileCheckpointSteps(local, baseLocal *domain.LocalWorkspace, removed []string, steps []FileStep) {
	if baseLocal != nil {
		for _, old := range baseLocal.Bindings {
			if !hasID(removed, old.EntityID) {
				continue
			}
			for _, step := range steps {
				if step.Kind == "quarantine" && under(old.ActualPath, step.From) {
					copy := old
					copy.Orphaned = true
					copy.AppliedRevision = nil
					local.Bindings = append(local.Bindings, copy)
					break
				}
			}
		}
	}
	for _, step := range steps {
		if !step.Done {
			continue
		}
		if step.Kind == "quarantine" {
			kept := []domain.Binding{}
			for _, b := range local.Bindings {
				if !under(b.ActualPath, step.From) {
					kept = append(kept, b)
				}
			}
			local.Bindings = kept
		} else {
			for i := range local.Bindings {
				b := &local.Bindings[i]
				if under(b.ActualPath, step.From) {
					b.ActualPath = step.To + strings.TrimPrefix(b.ActualPath, step.From)
				}
			}
		}
	}
}

func checkpoint(op FileOperation) domain.Snapshot {
	target := domain.Clone(op.Plan.Draft)
	_, baseLocal := op.Base.Find(op.Operation.WorkspaceID)
	w, local := target.Find(op.Operation.WorkspaceID)
	if local == nil && baseLocal != nil {
		retained := *baseLocal
		retained.Bindings = []domain.Binding{}
		retained.Diagnostics = []domain.Diagnostic{}
		target.Local.Workspaces = append(target.Local.Workspaces, retained)
		_, local = target.Find(op.Operation.WorkspaceID)
	}
	if local == nil {
		return target
	}
	finalPaths := map[string]string{}
	if w != nil {
		finalPaths = domain.WorkspacePaths(*w)
	}
	previous := bindingsByID(baseLocal)
	if op.Plan.Command == "repo.remove-checkout" && len(op.Steps) > 0 && !op.Steps[0].Done {
		if old := previous[op.Steps[0].EntityID]; old != nil {
			local.Bindings = append(local.Bindings, *old)
		}
	}
	for i := range local.Bindings {
		b := &local.Bindings[i]
		for _, step := range op.Steps {
			if step.EntityID == b.EntityID && step.Identity != "" {
				value := domain.Digest([]byte(step.Identity))
				b.DirectoryIdentity = &value
				break
			}
		}
		old := previous[b.EntityID]
		if old != nil && !(op.Plan.Command == "repo.bind" && b.EntityID == op.Plan.File.SelectedID) {
			b.ActualPath = old.ActualPath
		} else {
			// Separately staged child folders have their own identities, even when a parent
			// folder is also part of this plan.
			at := slices.IndexFunc(op.Steps, func(step FileStep) bool {
				return step.Kind == "mkdir" && step.EntityID == b.EntityID
			})
			if at >= 0 {
				b.ActualPath = op.Steps[at].From
				continue
			}
			for _, step := range op.Steps {
				if step.Kind == "stage" {
					continue
				}
				if under(b.ActualPath, step.To) {
					b.ActualPath = step.From + strings.TrimPrefix(b.ActualPath, step.To)
					break
				}
			}
		}
	}
	if !applyQuarantineCheckpoint(local, baseLocal, op.Plan.File.Removed, op.Steps) {
		applyFileCheckpointSteps(local, baseLocal, op.Plan.File.Removed, op.Steps)
	}
	revision := target.CatalogRevision()
	local.TargetRevision = &revision
	local.Diagnostics = []domain.Diagnostic{}
	for i := range local.Bindings {
		b := &local.Bindings[i]
		b.AppliedRevision = nil
		if filePlacementApplied(b, finalPaths[b.EntityID], previous[b.EntityID], op.Plan.File, op.Plan.Command) {
			b.AppliedRevision = &revision
		} else {
			local.Diagnostics = append(local.Diagnostics, domain.Diagnostic{Code: "INTERRUPTED", Message: "A planned placement is not yet applied.", EntityID: b.EntityID})
		}
	}
	if w == nil && len(local.Bindings) == 0 {
		items := []domain.LocalWorkspace{}
		for _, item := range target.Local.Workspaces {
			if item.WorkspaceID != op.Operation.WorkspaceID {
				items = append(items, item)
			}
		}
		target.Local.Workspaces = items
		if target.Local.ActiveID != nil && *target.Local.ActiveID == op.Operation.WorkspaceID {
			target.Local.ActiveID = nil
			if len(items) > 0 {
				value := items[0].WorkspaceID
				target.Local.ActiveID = &value
			}
		}
	}
	target.Refresh()
	return target
}
func (s *Store) checkpointAuthorized(root *os.Root, view View, op *FileOperation) (bool, error) {
	if view.Digest == nil {
		return false, nil
	}
	if hasID(op.Accepted, *view.Digest) {
		return true, nil
	}
	current, err := read(root, snapshotName(*view.Digest))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if domain.Digest(current) != *view.Digest {
		return false, domain.Fail("IO_FAILED", "The current snapshot backup failed its integrity check.")
	}
	currentWorkspace, currentLocal := view.Snapshot.Find(op.Operation.WorkspaceID)
	// Accept the unchanged workspace of a verified checkpoint after an
	// unrelated workspace commits to the shared snapshot.
	for _, digest := range slices.Backward(op.Accepted) {
		raw, err := read(root, snapshotName(digest))
		if errors.Is(err, os.ErrNotExist) {
			continue // An intent can be durable before its snapshot is written.
		}
		if err != nil {
			return false, err
		}
		if domain.Digest(raw) != digest {
			return false, domain.Fail("IO_FAILED", "A file checkpoint backup failed its integrity check.")
		}
		prior, err := s.snapshot(raw)
		if err != nil {
			return false, err
		}
		w, local := prior.Find(op.Operation.WorkspaceID)
		if prior.Local.DeviceID == view.Snapshot.Local.DeviceID &&
			domain.Hash(prior.Local.Sync) == domain.Hash(view.Snapshot.Local.Sync) &&
			domain.Hash(prior.SyncBase) == domain.Hash(view.Snapshot.SyncBase) &&
			domain.Hash(w) == domain.Hash(currentWorkspace) && domain.Hash(local) == domain.Hash(currentLocal) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) publishCheckpoint(root *os.Root, view View, op *FileOperation) (View, error) {
	ok, err := s.checkpointAuthorized(root, view, op)
	if err != nil {
		return view, err
	}
	if !ok {
		return view, domain.Fail("STATE_LOCKED", "Workspace metadata changed outside the journal's authorized checkpoints. No recovery overwrite was attempted.")
	}
	if op.Plan.Command == "trash.purge" {
		return view, nil
	}
	id := op.Operation.WorkspaceID
	planned := checkpoint(*op)
	w, local := planned.Find(id)
	target := domain.Clone(view.Snapshot)
	target.Catalog.Workspaces = slices.DeleteFunc(target.Catalog.Workspaces, func(w domain.Workspace) bool { return w.ID == id })
	target.Local.Workspaces = slices.DeleteFunc(target.Local.Workspaces, func(w domain.LocalWorkspace) bool { return w.WorkspaceID == id })
	if w != nil {
		target.Catalog.Workspaces = append(target.Catalog.Workspaces, *w)
	}
	if local != nil {
		revision := target.CatalogRevision()
		local.TargetRevision = &revision
		for i := range local.Bindings {
			if local.Bindings[i].AppliedRevision != nil {
				local.Bindings[i].AppliedRevision = &revision
			}
		}
		target.Local.Workspaces = append(target.Local.Workspaces, *local)
	}
	if active := target.Local.ActiveID; active != nil && *active == id && local == nil {
		target.Local.ActiveID = nil
		if len(target.Local.Workspaces) != 0 {
			target.Local.ActiveID = &target.Local.Workspaces[0].WorkspaceID
		}
	} else if active == nil && local != nil && planned.Local.ActiveID != nil && *planned.Local.ActiveID == id {
		target.Local.ActiveID = &id
	}
	target.Refresh()
	hash := domain.Hash(target)
	if hash != *view.Digest {
		if len(target.Receipts) != 0 {
			if err := s.compactReceiptHistory(root, &target); err != nil {
				return view, err
			}
			hash = domain.Hash(target)
		}
		if !hasID(op.Accepted, hash) {
			op.Accepted = append(op.Accepted, hash)
		}
		op.Published = true
		if err := s.saveOperation(root, *op); err != nil {
			return view, err
		}
		if err := s.commit(root, view, target); err != nil {
			return view, err
		}
		view = View{Initialized: true, Snapshot: target, Digest: &hash}
	}
	desired, _ := op.Plan.Draft.Find(id)
	for _, action := range op.Plan.Plan.Actions {
		if action["kind"] == "catalog-write" && domain.Hash(w) == domain.Hash(desired) && actionState(*op, action["id"].(string)) != "succeeded" {
			s.actionEvent(op, action["id"].(string), "succeeded", "")
			if err := s.saveOperation(root, *op); err != nil {
				return view, err
			}
		}
	}
	return view, nil
}
