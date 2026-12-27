package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func (s *Store) sourceOperation(root *os.Root, operationID, workspaceID, entityID string) (FileOperation, FileStep, error) {
	ops, err := s.operations(root)
	if err != nil {
		return FileOperation{}, FileStep{}, err
	}
	for _, op := range ops {
		if op.Operation.ID != operationID || op.Operation.WorkspaceID != workspaceID {
			continue
		}
		for _, step := range op.Steps {
			if step.Kind != "quarantine" || step.EntityID != entityID || !step.Done {
				continue
			}
			if indexReceipts(ops)[receiptKey{operationID, entityID}].Kind != "" {
				return op, step, domain.Fail("RESOURCE_NOT_FOUND", "This quarantine receipt has already been restored or purged.")
			}
			return op, step, nil
		}
	}
	return FileOperation{}, FileStep{}, domain.Fail("RESOURCE_NOT_FOUND", "The selected local quarantine receipt was not found.")
}
func (op FileOperation) originalWorkspace(id string) (*domain.Workspace, *domain.LocalWorkspace) {
	original, local := op.Base.Find(id)
	if catalog := op.Plan.File.OrphanCatalog; catalog != nil {
		if len(catalog.Workspaces) != 1 || catalog.Workspaces[0].ID != id {
			return nil, local
		}
		original = &catalog.Workspaces[0]
	} else if op.Plan.File.OrphanSource != nil {
		original = op.Plan.File.OrphanSource
	}
	return original, local
}

func (s *Store) restoreWorkspaceBase(root *os.Root, base domain.Snapshot, change Change) (domain.Snapshot, error) {
	op, _, err := s.sourceOperation(root, argString(change.Arguments, "operationId"), change.WorkspaceID, argString(change.Arguments, "entityId"))
	if err != nil {
		return base, err
	}
	if op.Operation.DeviceID != base.Local.DeviceID {
		return base, domain.Fail("PLAN_DEVICE_MISMATCH", "The receipt belongs to another device.")
	}
	old, local := op.originalWorkspace(change.WorkspaceID)
	if old == nil || local == nil {
		return base, domain.Fail("RESOURCE_NOT_FOUND", "The receipt lacks its original workspace metadata.")
	}
	others := []string{}
	for _, w := range base.Local.Workspaces {
		if w.WorkspaceID == change.WorkspaceID {
			continue
		}
		others = append(others, w.Root)
	}
	if _, _, err = VerifyRoot(op.Plan.File.Root, s.Directory, others); err != nil {
		return base, err
	}
	base = domain.Clone(base)
	workspace := domain.Clone(*old)
	workspace.Categories = []domain.Category{}
	workspace.Repositories = []domain.Repository{}
	base.Catalog.Workspaces = append(base.Catalog.Workspaces, workspace)
	_, existingLocal := base.Find(change.WorkspaceID)
	if existingLocal == nil {
		base.Local.Workspaces = append(base.Local.Workspaces, domain.LocalWorkspace{WorkspaceID: workspace.ID, Root: op.Plan.File.Root, Bindings: []domain.Binding{}, Diagnostics: []domain.Diagnostic{}})
	}
	if base.Local.ActiveID == nil {
		value := workspace.ID
		base.Local.ActiveID = &value
	}
	base.Refresh()
	return base, nil
}
func (s *Store) legacyRestoreEntries(root *os.Root, source FileOperation, entityID string) (map[string]string, error) {
	ops, err := s.operations(root)
	if err != nil {
		return nil, err
	}
	entries := map[string]string{}
	for _, op := range ops {
		file := op.Plan.File
		if op.Operation.WorkspaceID != source.Operation.WorkspaceID ||
			op.Operation.DeviceID != source.Operation.DeviceID ||
			op.Plan.Command != "trash.restore" || file.RestoreOperation != source.Operation.ID ||
			file.RestoreEntity == entityID || !slices.ContainsFunc(op.Steps, func(step FileStep) bool {
			return step.Kind == "restore" && step.EntityID == file.RestoreEntity && step.Done
		}) {
			continue
		}
		workspace, local := op.Plan.Draft.Find(source.Operation.WorkspaceID)
		if workspace == nil {
			continue
		}
		bound := bindingsByID(local)
		before, _ := op.Base.Find(source.Operation.WorkspaceID)
		var oldPaths map[string]string
		if before != nil {
			oldPaths = domain.WorkspacePaths(*before)
		}
		for _, c := range workspace.Categories {
			if bound[c.ID] == nil && oldPaths[c.ID] == "" {
				entries[c.ID] = domain.Hash(c)
			}
		}
		for _, r := range workspace.Repositories {
			if bound[r.ID] == nil && oldPaths[r.ID] == "" {
				entries[r.ID] = domain.Hash(r)
			}
		}
	}
	return entries, nil
}

func (s *Store) restoreTarget(ctx context.Context, root, workspace *os.Root, target domain.Snapshot, change Change, draft FileDraft) (domain.Snapshot, FileDraft, string, string, error) {
	operationID, entityID := argString(change.Arguments, "operationId"), argString(change.Arguments, "entityId")
	op, step, err := s.sourceOperation(root, operationID, change.WorkspaceID, entityID)
	if err != nil {
		return target, draft, "", "", err
	}
	if op.Operation.DeviceID != target.Local.DeviceID || op.Plan.File.RootIdentity != draft.RootIdentity {
		return target, draft, "", "", domain.Fail("PLAN_DEVICE_MISMATCH", "The receipt does not match this device and root directory.")
	}
	original, oldLocal := op.originalWorkspace(change.WorkspaceID)
	tw, tl := target.Find(change.WorkspaceID)
	if original == nil || oldLocal == nil || tw == nil || tl == nil {
		return target, draft, "", "", domain.Fail("RESOURCE_NOT_FOUND", "The original subtree metadata is unavailable.")
	}
	destination := argString(change.Arguments, "destination")
	if destination == "" {
		destination = step.From
	}
	if err = fileops.Relative(destination, false); err != nil {
		return target, draft, "", "", err
	}
	paths := domain.WorkspacePaths(*tw)
	var parentID *string
	if path.Dir(destination) != "." {
		for _, c := range tw.Categories {
			if paths[c.ID] == path.Dir(destination) {
				value := c.ID
				parentID = &value
				b := binding(tl, c.ID)
				if b == nil || b.ActualPath != path.Dir(destination) {
					return target, draft, "", "", domain.Fail("BINDING_AMBIGUOUS", "The restore parent must have its desired actual binding.")
				}
			}
		}
		if parentID == nil {
			return target, draft, "", "", domain.Fail("RESOURCE_NOT_FOUND", "Restore into the root or an existing registered category.")
		}
	}
	originalPaths := domain.WorkspacePaths(*original)
	actualBindings := bindingsByID(oldLocal)
	categoriesAt := make(map[string]string)
	for _, b := range oldLocal.Bindings {
		if b.Kind == "category" && under(b.ActualPath, step.From) {
			categoriesAt[b.ActualPath] = b.EntityID
		}
	}
	// A bound entity follows its physical receipt. An unbound catalog entry
	// follows the closest category with a known physical location.
	desiredIDs := make(map[string]string, len(originalPaths))
	for id, p := range originalPaths {
		desiredIDs[p] = id
	}
	ids := make(map[string]bool)
	for id, p := range originalPaths {
		for ; p != "."; p = path.Dir(p) {
			if b := actualBindings[desiredIDs[p]]; b != nil {
				ids[id] = under(b.ActualPath, step.From)
				break
			}
		}
	}
	restoredParent := func(id string, oldParent *string) *string {
		if id == entityID {
			return parentID
		}
		if oldParent != nil && ids[*oldParent] {
			return oldParent
		}
		if b := actualBindings[id]; b != nil {
			for p := path.Dir(b.ActualPath); under(p, step.From); p = path.Dir(p) {
				if candidate := categoriesAt[p]; ids[candidate] {
					return &candidate
				}
			}
		}
		return parentID
	}
	// Earlier versions published a detached child's catalog entry when
	// restoring its parent. Reclaim only unchanged entries from that receipt.
	boundNow := bindingsByID(tl)
	var retainedRepositoryID string
	var legacy map[string]string
	reclaim := map[string]bool{}
	checkExisting := func(owner, id string, entry any) error {
		if owner == change.WorkspaceID && boundNow[id] == nil {
			if legacy == nil {
				var err error
				legacy, err = s.legacyRestoreEntries(root, op, entityID)
				if err != nil {
					return err
				}
			}
			if legacy[id] == domain.Hash(entry) {
				reclaim[id] = true
				return nil
			}
		}
		return domain.Fail("NAME_CONFLICT", "A restored identity is already present in the catalog.")
	}
	for _, current := range target.Catalog.Workspaces {
		for _, c := range current.Categories {
			if ids[c.ID] {
				if err := checkExisting(current.ID, c.ID, c); err != nil {
					return target, draft, "", "", err
				}
			}
		}
		for _, r := range current.Repositories {
			if ids[r.ID] {
				if op.Plan.Command == "repo.remove-checkout" && r.ID == entityID &&
					current.ID == change.WorkspaceID && boundNow[r.ID] == nil {
					if old := editRepo(original, r.ID); old != nil && domain.SameGitHub(old.GitHub, r.GitHub) {
						retainedRepositoryID = r.ID
						continue
					}
				}
				if err := checkExisting(current.ID, r.ID, r); err != nil {
					return target, draft, "", "", err
				}
			}
		}
	}
	if len(reclaim) != 0 {
		tw.Categories = slices.DeleteFunc(tw.Categories, func(c domain.Category) bool { return reclaim[c.ID] })
		tw.Repositories = slices.DeleteFunc(tw.Repositories, func(r domain.Repository) bool { return reclaim[r.ID] })
	}
	for _, c := range original.Categories {
		if !ids[c.ID] {
			continue
		}
		copy := c
		copy.ParentID = restoredParent(c.ID, c.ParentID)
		if c.ID == entityID {
			copy.Name = path.Base(destination)
		}
		tw.Categories = append(tw.Categories, copy)
	}
	for _, r := range original.Repositories {
		if !ids[r.ID] {
			continue
		}
		copy := r
		copy.CategoryID = restoredParent(r.ID, r.CategoryID)
		if r.ID == entityID {
			copy.DirectoryName = path.Base(destination)
		}
		b := actualBindings[r.ID]
		if b != nil && under(b.ActualPath, step.From) {
			actual := step.To + strings.TrimPrefix(b.ActualPath, step.From)
			gitlab, err := gitLabForRepository(root, r)
			if err != nil {
				return target, draft, "", "", err
			}
			observed, err := discovery.Observe(ctx, workspace, actual)
			if err != nil || !observedRemoteMatches(observed, r, gitlab) {
				return target, draft, "", "", domain.Fail("BINDING_AMBIGUOUS", "A quarantined repository no longer matches its recorded identity.")
			}
		}
		if r.ID != retainedRepositoryID {
			tw.Repositories = append(tw.Repositories, copy)
		}
	}
	for _, b := range oldLocal.Bindings {
		if ids[b.EntityID] && under(b.ActualPath, step.From) {
			quarantined := step.To + strings.TrimPrefix(b.ActualPath, step.From)
			identity, e := fileops.ID(workspace, quarantined)
			if e != nil || !matchesNativeDirectoryIdentity(&b, identity) {
				return target, draft, "", "", domain.Fail("BINDING_AMBIGUOUS", "A quarantined folder no longer matches its recorded directory identity.")
			}
			copy := b
			copy.ActualPath = destination + strings.TrimPrefix(b.ActualPath, step.From)
			copy.AppliedRevision = nil
			copy.Orphaned = false
			tl.Bindings = append(tl.Bindings, copy)
		}
	}
	actual, err := fileops.ID(workspace, step.To)
	if err != nil || actual != step.Identity {
		return target, draft, "", "", domain.Fail("PLAN_STALE", "The quarantined directory is missing, linked, or replaced.")
	}
	draft.RestoreOperation = operationID
	draft.RestoreEntity = entityID
	draft.SelectedID = entityID
	draft.StructuralInspection = op.Plan.Command == "repo.remove-checkout"
	return target, draft, step.To, destination, nil
}

type receiptKey struct{ operation, entity string }
type receiptIndex map[receiptKey]FileStep

func indexReceipts(ops []FileOperation) receiptIndex {
	index := receiptIndex{}
	for i := range ops {
		file := ops[i].Plan.File
		if file == nil || file.RestoreOperation == "" {
			continue
		}
		for _, step := range ops[i].Steps {
			if step.Done && step.EntityID == file.RestoreEntity && (step.Kind == "restore" || step.Kind == "purge") {
				index[receiptKey{file.RestoreOperation, step.EntityID}] = step
			}
		}
	}
	return index
}

func quarantineReceipts(op FileOperation, index receiptIndex) []map[string]any {
	rows := []map[string]any{}
	for _, step := range op.Steps {
		if step.Kind != "quarantine" || !step.Done {
			continue
		}
		outcome := index[receiptKey{op.Operation.ID, step.EntityID}]
		if outcome.Kind == "purge" {
			continue
		}
		state := "quarantined"
		var restored *string
		if outcome.Kind == "restore" {
			state = "restored"
			restored = &outcome.To
		}
		ack := false
		if removal, ok := op.Plan.Plan.Removal.(map[string]any); ok {
			value, _ := removal["acknowledgeRisk"].(bool)
			ack = value
		}
		receipt := map[string]any{"format": "warigari.quarantine-receipt", "schemaVersion": 1, "operationId": op.Operation.ID, "deviceId": op.Operation.DeviceID, "workspaceId": op.Operation.WorkspaceID, "entityId": step.EntityID, "originalRelativePath": step.From, "quarantinedAt": op.Operation.Started, "state": state, "restoredRelativePath": restored, "riskAcknowledged": ack, "riskReasons": op.Plan.File.Risk}
		rows = append(rows, receipt)
	}
	return rows
}
func (s *Store) Trash(ctx context.Context, workspaceID string) ([]map[string]any, error) {
	return s.trash(ctx, workspaceID, false)
}
func (s *Store) InspectTrash(ctx context.Context, workspaceID string) ([]map[string]any, error) {
	return s.trash(ctx, workspaceID, true)
}
func (s *Store) trash(ctx context.Context, workspaceID string, detailed bool) ([]map[string]any, error) {
	rows := []map[string]any{}
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		ops, err := s.operations(root)
		if err != nil {
			return err
		}
		index := indexReceipts(ops)
		staged := map[receiptKey]bool{}
		if detailed {
			for i := range ops {
				op := &ops[i]
				if op.Plan.Command == "trash.purge" && mustFinishDiscard(*op) {
					staged[receiptKey{op.Plan.File.RestoreOperation, op.Plan.File.RestoreEntity}] = true
				}
			}
		}
		for _, op := range ops {
			if op.Operation.WorkspaceID != workspaceID {
				continue
			}
			if !detailed {
				rows = append(rows, quarantineReceipts(op, index)...)
				continue
			}
			for _, step := range op.Steps {
				if step.Kind != "quarantine" || !step.Done {
					continue
				}
				var status string
				switch index[receiptKey{op.Operation.ID, step.EntityID}].Kind {
				case "restore":
					status = "restored"
				case "purge":
					status = "purged"
				default:
					status = "unknown"
					if !staged[receiptKey{op.Operation.ID, step.EntityID}] {
						status = receiptStatus(view.Snapshot, op, step)
					}
				}
				rows = append(rows, map[string]any{"operationId": op.Operation.ID, "entityId": step.EntityID, "originalRelativePath": step.From, "status": status})
			}
		}
		return nil
	})
	return rows, err
}

func quarantinePath(operation, entity string) string {
	return ".warigari/trash/" + operation + "/" + entity
}

func receiptStatus(snapshot domain.Snapshot, op FileOperation, step FileStep) string {
	_, local := snapshot.Find(op.Operation.WorkspaceID)
	if snapshot.Local.DeviceID != op.Operation.DeviceID || (local != nil && local.Root != op.Plan.File.Root) || step.To != quarantinePath(op.Operation.ID, step.EntityID) {
		return "unknown"
	}
	canonical, err := filepath.EvalSymlinks(op.Plan.File.Root)
	if err != nil || canonical != op.Plan.File.Root {
		return "unknown"
	}
	root, err := os.OpenRoot(op.Plan.File.Root)
	if err != nil {
		return "unknown"
	}
	defer root.Close()
	id, err := fileops.ID(root, ".")
	if err != nil || id != op.Plan.File.RootIdentity {
		return "unknown"
	}
	parent := path.Dir(step.To)
	id, err = fileops.ID(root, parent)
	if errors.Is(err, os.ErrNotExist) {
		return "missing"
	}
	if err != nil || id != op.Parents[parent] {
		return "unknown"
	}
	id, err = fileops.ID(root, step.To)
	if errors.Is(err, os.ErrNotExist) {
		return "missing"
	}
	if err != nil || id != step.Identity {
		return "unknown"
	}
	return "recoverable"
}

func (s *Store) preparePurge(ctx context.Context, root, workspace *os.Root, snapshot domain.Snapshot, change Change, draft *FileDraft) error {
	operation, id := argString(change.Arguments, "operationId"), argString(change.Arguments, "entityId")
	op, source, err := s.sourceOperation(root, operation, change.WorkspaceID, id)
	if err != nil {
		return err
	}
	if op.Plan.File.Root != draft.Root || op.Plan.File.RootIdentity != draft.RootIdentity || receiptStatus(snapshot, op, source) != "recoverable" {
		return domain.Fail("PLAN_STALE", "The quarantined copy or its parent cannot be verified.")
	}
	draft.RestoreOperation, draft.RestoreEntity, draft.SelectedID = operation, id, id
	draft.OriginalPath = source.From
	destination := checkoutDeletionPath(draft.OperationID, id)
	step, err := s.observeMove(ctx, workspace, draft, id, source.To, destination, "discard", true)
	if err != nil {
		return err
	}
	if step.Identity != source.Identity || draft.Parents[path.Dir(source.To)] != op.Parents[path.Dir(source.To)] {
		return domain.Fail("PLAN_STALE", "The quarantine receipt no longer matches.")
	}
	draft.Manifest, err = fileops.ReviewTree(ctx, workspace, source.To)
	if err != nil {
		return err
	}
	draft.Steps = []FileStep{step, {Kind: "purge", From: destination, To: destination, EntityID: id, Identity: step.Identity}}
	return nil
}
