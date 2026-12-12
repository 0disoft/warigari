package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type OperationEntry struct {
	Sequence   int                `json:"sequence"`
	ActionID   string             `json:"actionId"`
	State      string             `json:"state"`
	Time       string             `json:"observedAt"`
	ActualPath string             `json:"actualRelativePath,omitempty"`
	Error      *domain.Diagnostic `json:"error,omitempty"`
}
type Operation struct {
	Format      string              `json:"format"`
	Version     int                 `json:"schemaVersion"`
	ID          string              `json:"id"`
	PlanID      string              `json:"planId"`
	DeviceID    string              `json:"deviceId"`
	WorkspaceID string              `json:"workspaceId"`
	State       string              `json:"state"`
	Started     string              `json:"startedAt"`
	Finished    *string             `json:"finishedAt"`
	Selected    []string            `json:"selectedEntityIds"`
	Entries     []OperationEntry    `json:"entries"`
	Errors      []domain.Diagnostic `json:"errors"`
}
type FileOperation struct {
	Parents       map[string]string `json:"parents"`
	Format        string            `json:"format"`
	Version       int               `json:"schemaVersion"`
	Operation     Operation         `json:"operation"`
	Plan          WorkspacePlan     `json:"plan"`
	Base          domain.Snapshot   `json:"base"`
	RequestID     string            `json:"requestId"`
	RequestDigest string            `json:"requestDigest"`
	Steps         []FileStep        `json:"steps"`
	Pending       int               `json:"pendingStep"`
	Accepted      []string          `json:"acceptedSnapshotDigests"`
	Published     bool              `json:"published"`
}
type OperationError struct {
	Fault       *domain.Fault
	OperationID string
	Partial     bool
}

func (e *OperationError) Error() string { return e.Fault.Message }
func (e *OperationError) Unwrap() error { return e.Fault }
func operationError(op FileOperation, err error) error {
	var fault *domain.Fault
	if !errors.As(err, &fault) {
		fault = &domain.Fault{Code: "IO_FAILED", Message: "The file operation stopped. Inspect its journal and resume or cancel explicitly."}
	}
	return &OperationError{Fault: fault, OperationID: op.Operation.ID, Partial: op.Published}
}

func cancelledFileOperation(op FileOperation) error {
	return &OperationError{
		Fault:       &domain.Fault{Code: "PLAN_BLOCKED", Message: "This file operation was cancelled. Review a fresh plan to continue."},
		OperationID: op.Operation.ID,
	}
}

var operationFile = regexp.MustCompile(`^op_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.json$`)

func (s *Store) operations(root *os.Root) ([]FileOperation, error) {
	return s.fileOperations(root, false)
}

func (s *Store) fileOperations(root *os.Root, recoveryOnly bool) ([]FileOperation, error) {
	result := []FileOperation{}
	if root == nil {
		return result, nil
	}
	entries, err := list(root, "operations")
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	s.fileValidationMu.Lock()
	defer s.fileValidationMu.Unlock()
	validated := make(map[string][32]byte)
	for _, entry := range entries {
		name := entry.Name()
		if !operationFile.MatchString(name) {
			continue
		}
		raw, err := read(root, "operations/"+name)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(raw)
		previous, known := s.fileValidated[name]
		unchanged := known && previous == digest
		if unchanged && recoveryOnly {
			// Only fully validated terminal records enter the cache.
			validated[name] = digest
			continue
		}
		op, err := s.decodeFileOperation(raw, name, unchanged)
		if err != nil {
			return nil, err
		}
		running := active(op)
		if !running {
			validated[name] = digest
		}
		if running || !recoveryOnly {
			result = append(result, op)
		}
	}
	s.fileValidated = validated
	return result, nil
}

func (s *Store) decodeFileOperation(raw []byte, name string, validated bool) (FileOperation, error) {
	var op FileOperation
	if !validated {
		if err := s.checkDocument("file-operation", raw); err != nil {
			return op, err
		}
	}
	if err := json.Unmarshal(raw, &op); err != nil {
		return op, domain.Fail("SCHEMA_INVALID", "Invalid file-operation journal.")
	}
	if validated {
		return op, nil
	}
	var err error
	if op.Operation.ID+".json" != name || op.Plan.File == nil || op.Operation.ID != op.Plan.File.OperationID || op.Operation.PlanID != op.Plan.Plan.ID || op.Operation.WorkspaceID != op.Plan.Plan.WorkspaceID {
		return op, domain.Fail("SCHEMA_INVALID", "The operation does not match its immutable plan.")
	}
	if !fileCommand(op.Plan.Command) {
		return op, domain.Fail("SCHEMA_INVALID", "A filesystem journal requires a supported file command.")
	}
	if _, err = s.snapshotBytes(op.Base); err != nil {
		return op, err
	}
	if _, err = s.snapshotBytes(op.Plan.Draft); err != nil {
		return op, err
	}
	if err = s.Validator.CheckTyped("plan", op.Plan.Plan, nil); err != nil {
		return op, err
	}
	if op.Operation.DeviceID != op.Base.Local.DeviceID || op.Operation.DeviceID != op.Plan.Plan.DeviceID || op.Plan.RootEvidence != domain.Hash(op.Plan.File) || len(op.Steps) != len(op.Plan.File.Steps) {
		return op, domain.Fail("SCHEMA_INVALID", "The file journal's identities, draft, or action count changed.")
	}
	pendingFound := false
	for i, step := range op.Steps {
		original := op.Plan.File.Steps[i]
		if step.Kind != original.Kind || step.EntityID != original.EntityID || step.To != original.To {
			return op, domain.Fail("SCHEMA_INVALID", "The executable action differs from its saved plan.")
		}
		if err = fileops.Relative(step.From, true); err != nil {
			return op, err
		}
		if err = fileops.Relative(step.To, true); err != nil {
			return op, err
		}
		if step.Kind == "discard" || step.Kind == "purge" {
			permanent, _ := op.Plan.Arguments["permanent"].(bool)
			destination := checkoutDeletionPath(op.Operation.ID, step.EntityID)
			if op.Plan.Command != "repo.remove-checkout" || !permanent || len(op.Steps) != 2 ||
				step.EntityID != op.Plan.File.SelectedID || step.To != destination ||
				op.Steps[0].Kind != "discard" || op.Steps[1].Kind != "purge" ||
				op.Steps[0].Identity != op.Steps[1].Identity ||
				(step.Kind == "purge" && step.From != destination) {
				return op, domain.Fail("SCHEMA_INVALID", "A permanent deletion must target its own staged checkout.")
			}
			if step.Kind == "discard" {
				if err = fileops.Relative(step.From, false); err != nil {
					return op, err
				}
			}
		}
		if step.Kind == "mkdir" {
			if step.From != ".warigari/staging/"+op.Operation.ID+"/"+step.EntityID || step.Identity == "" {
				return op, domain.Fail("SCHEMA_INVALID", "Invalid owned creation staging path.")
			}
		} else if step.From != original.From || step.Identity != original.Identity || step.Evidence != original.Evidence {
			return op, domain.Fail("SCHEMA_INVALID", "The executable source evidence changed.")
		}
		if !step.Done {
			pendingFound = true
		} else if pendingFound {
			return op, domain.Fail("SCHEMA_INVALID", "Completed file actions must form a prefix.")
		}
		if op.Pending == i && step.Done {
			return op, domain.Fail("SCHEMA_INVALID", "A completed action cannot be pending.")
		}
	}
	if op.Pending >= len(op.Steps) {
		return op, domain.Fail("SCHEMA_INVALID", "Invalid pending action index.")
	}
	if op.Operation.State == "succeeded" && pendingFound {
		return op, domain.Fail("SCHEMA_INVALID", "A successful operation cannot hide incomplete file work.")
	}
	if op.Operation.State == "succeeded" {
		for _, action := range op.Plan.Plan.Actions {
			if actionState(op, action["id"].(string)) != "succeeded" {
				return op, domain.Fail("SCHEMA_INVALID", "A successful journal must account for every planned action.")
			}
		}
	}
	return op, nil
}

func (s *Store) saveOperation(root *os.Root, op FileOperation) error {
	raw, _ := domain.Encode(op)
	if err := s.checkDocument("file-operation", raw); err != nil {
		return err
	}
	if err := directory(root, "operations"); err != nil {
		return err
	}
	return atomic(root, "operations/"+op.Operation.ID+".json", raw)
}
func active(op FileOperation) bool {
	return op.Operation.State == "running" || op.Operation.State == "interrupted" || op.Operation.State == "partially-succeeded"
}
func (s *Store) guardOperations(root *os.Root, workspaceIDs ...string) error {
	if err := s.guardFileOperations(root, workspaceIDs...); err != nil {
		return err
	}
	if err := s.guardGit(root); err != nil {
		return err
	}
	return s.guardSync(root)
}
func (s *Store) guardFileOperations(root *os.Root, workspaceIDs ...string) error {
	ops, err := s.fileOperations(root, true)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if len(workspaceIDs) == 0 || workspaceIDs[0] == "" || workspaceIDs[0] == op.Operation.WorkspaceID {
			return &OperationError{Fault: &domain.Fault{Code: "STATE_LOCKED", Message: "An interrupted file operation must be resumed or explicitly cancelled before another mutation."}, OperationID: op.Operation.ID}
		}
	}
	return nil
}
func actionState(op FileOperation, id string) string {
	state := ""
	for _, entry := range op.Operation.Entries {
		if entry.ActionID == id {
			state = entry.State
		}
	}
	return state
}
func (s *Store) actionEvent(op *FileOperation, id, state, actual string) {
	op.Operation.Entries = append(op.Operation.Entries, OperationEntry{Sequence: len(op.Operation.Entries) + 1, ActionID: id, State: state, Time: time.Now().UTC().Format(time.RFC3339Nano), ActualPath: actual})
}
func (s *Store) event(op *FileOperation, index int, state, actual string) {
	step := op.Steps[index]
	kind := step.Kind
	if kind == "stage" {
		kind = "move"
		if state == "succeeded" {
			state = "started"
		}
	}
	if kind == "discard" {
		kind = "purge"
		if state == "succeeded" {
			state = "started"
		}
	}
	for _, action := range op.Plan.Plan.Actions {
		if action["entityId"] == step.EntityID && action["kind"] == kind {
			s.actionEvent(op, action["id"].(string), state, actual)
			return
		}
	}
}

func (s *Store) workspaceForOperation(op FileOperation, snapshot domain.Snapshot) (*os.Root, error) {
	var others []string
	for _, item := range snapshot.Local.Workspaces {
		if item.WorkspaceID != op.Operation.WorkspaceID {
			others = append(others, item.Root)
		}
	}
	canonical, _, err := VerifyRoot(op.Plan.File.Root, s.Directory, others)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	id, err := fileops.ID(root, ".")
	if err != nil || id != op.Plan.File.RootIdentity {
		root.Close()
		return nil, domain.Fail("PLAN_STALE", "The operation's workspace root was replaced.")
	}
	return root, nil
}
func (s *Store) inferStep(root *os.Root, op *FileOperation) error {
	if op.Pending < 0 {
		return nil
	}
	if op.Pending >= len(op.Steps) {
		return domain.Fail("SCHEMA_INVALID", "Invalid pending file action.")
	}
	step := &op.Steps[op.Pending]
	source, se := fileops.ID(root, step.From)
	if step.Kind == "purge" {
		parent := path.Dir(step.From)
		if actual, err := fileops.ID(root, parent); err != nil || actual != op.Parents[parent] {
			return domain.Fail("PLAN_STALE", "The deletion staging directory changed.")
		}
		if errors.Is(se, os.ErrNotExist) {
			step.Done = true
			s.event(op, op.Pending, "succeeded", "")
		} else if se != nil || source != step.Identity {
			return domain.Fail("PLAN_STALE", "The staged checkout was replaced before deletion could be confirmed.")
		}
		op.Pending = -1
		return nil
	}
	target, te := fileops.ID(root, step.To)
	if te == nil && target == step.Identity && errors.Is(se, os.ErrNotExist) {
		step.Done = true
		s.event(op, op.Pending, "succeeded", step.To)
		op.Pending = -1
		return nil
	}
	if se == nil && source == step.Identity {
		op.Pending = -1
		return nil
	}

	return domain.Fail("PRECONDITION_FAILED", "The interrupted source/destination evidence is ambiguous. Preserve both locations and inspect manually.")
}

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
func (s *Store) reconcileFiles(root *os.Root, view View, ops []FileOperation, unavailable func(string, error)) (View, error) {
	for _, op := range ops {
		if !active(op) {
			continue
		}
		if op.Operation.DeviceID != view.Snapshot.Local.DeviceID {
			return view, domain.Fail("PLAN_DEVICE_MISMATCH", "A pending journal belongs to another device.")
		}
		if r, err := s.findReceipt(root, view.Snapshot, op.Plan.Plan.ID); err != nil {
			return view, err
		} else if r != nil {
			for _, action := range op.Plan.Plan.Actions {
				if actionState(op, action["id"].(string)) != "succeeded" {
					s.actionEvent(&op, action["id"].(string), "succeeded", "")
				}
			}
			now := time.Now().UTC().Format(time.RFC3339Nano)
			op.Operation.State = "succeeded"
			op.Operation.Finished = &now
			op.Operation.Errors = []domain.Diagnostic{}
			if err := s.saveOperation(root, op); err != nil {
				return view, err
			}
			continue
		}
		workspace, err := s.workspaceForOperation(op, view.Snapshot)
		if err != nil {
			if unavailable != nil {
				unavailable(op.Operation.ID, err)
				continue
			}
			return view, operationError(op, err)
		}
		pending := op.Pending
		err = s.inferStep(workspace, &op)
		workspace.Close()
		if err != nil {
			var fault *domain.Fault
			if unavailable != nil && errors.As(err, &fault) && fault.Code == "PRECONDITION_FAILED" {
				unavailable(op.Operation.ID, err)
				continue
			}
			return view, operationError(op, err)
		}
		done := false
		for _, step := range op.Steps {
			done = done || step.Done
		}
		if op.Published || done {
			view, err = s.publishCheckpoint(root, view, &op)
			if err != nil {
				return view, operationError(op, err)
			}
		}
		if op.Operation.State != "interrupted" || op.Operation.Finished == nil {
			op.Operation.State = "interrupted"
			now := time.Now().UTC().Format(time.RFC3339Nano)
			op.Operation.Finished = &now
		} else if op.Pending == pending {
			continue
		}
		if err = s.saveOperation(root, op); err != nil {
			return view, err
		}
	}
	return view, nil
}
func (s *Store) internalDirectory(root *os.Root, name string) error {
	for _, part := range []string{".warigari", path.Dir(name), name} {
		if part == "." {
			continue
		}
		if err := discovery.NoLinks(root, part, true); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return domain.Fail("PATH_INVALID", "The reserved recovery area is linked or unreadable.")
		}
		if err := root.MkdirAll(part, 0700); err != nil {
			return err
		}
		if err := discovery.NoLinks(root, part, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyFiles(ctx context.Context, root *os.Root, view View, plan WorkspacePlan, requestID, digest string) (domain.Receipt, error) {
	if r, err := s.receiptByRequest(root, view.Snapshot, requestID, digest); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		return *r, nil
	}
	if r, err := s.findReceipt(root, view.Snapshot, plan.Plan.ID); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		if err := s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
			return domain.Receipt{}, err
		}
		return s.recordPlanReplay(root, view, *r, requestID, digest, "Recovery superseded this plan.")
	}
	ops, err := s.operations(root)
	if err != nil {
		return domain.Receipt{}, err
	}
	for _, op := range ops {
		if op.Operation.PlanID == plan.Plan.ID || op.RequestID == requestID {
			if op.RequestID == requestID && op.RequestDigest != digest {
				return domain.Receipt{}, domain.Fail("REQUEST_ID_REUSED", "This request belongs to another file operation.")
			}
			if op.Operation.State == "cancelled" {
				return domain.Receipt{}, cancelledFileOperation(op)
			}
			return domain.Receipt{}, operationError(op, domain.Fail("INTERRUPTED", "Inspect the recorded operation and resume it explicitly."))
		}
	}
	if err = s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
		return domain.Receipt{}, err
	}
	if plan.Plan.State != "ready" {
		return domain.Receipt{}, domain.Fail("PLAN_BLOCKED", "Resolve the blocked plan before applying it.")
	}
	if plan.Plan.DeviceID != view.Snapshot.Local.DeviceID {
		return domain.Receipt{}, domain.Fail("PLAN_DEVICE_MISMATCH", "This plan belongs to another device.")
	}
	if plan.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || plan.Plan.LocalRevision != view.Snapshot.Local.Revision {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "Settings changed. Create a fresh file plan.")
	}
	fresh, err := s.prepareFiles(ctx, root, view, Change{Command: plan.Command, WorkspaceID: plan.Plan.WorkspaceID, Arguments: plan.Arguments}, false, plan.File)
	if err != nil {
		return domain.Receipt{}, err
	}
	if fresh.Plan.State != "ready" || domain.Hash(fresh.File) != domain.Hash(plan.File) || domain.Hash(fresh.Plan.Actions) != domain.Hash(plan.Plan.Actions) || domain.Hash(fresh.Plan.Preconditions) != domain.Hash(plan.Plan.Preconditions) || fresh.Draft.CatalogRevision() != plan.Draft.CatalogRevision() || fresh.Draft.Local.Revision != plan.Draft.Local.Revision {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "File observations, actions, or staged metadata changed. Create a fresh plan.")
	}
	op := FileOperation{Format: "warigari.file-operation", Version: 1, Operation: Operation{Format: "warigari.operation", Version: 1, ID: plan.File.OperationID, PlanID: plan.Plan.ID, DeviceID: plan.Plan.DeviceID, WorkspaceID: plan.Plan.WorkspaceID, State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano), Selected: []string{}, Entries: []OperationEntry{}, Errors: []domain.Diagnostic{}}, Plan: plan, Base: snapshotForPlan(view.Snapshot), RequestID: requestID, RequestDigest: digest, Steps: domain.Clone(plan.File.Steps), Pending: -1, Accepted: []string{*view.Digest}, Parents: domain.Clone(plan.File.Parents)}
	for _, step := range op.Steps {
		if !hasID(op.Operation.Selected, step.EntityID) {
			op.Operation.Selected = append(op.Operation.Selected, step.EntityID)
		}
	}
	workspace, err := s.workspaceForOperation(op, view.Snapshot)
	if err != nil {
		return domain.Receipt{}, err
	}
	defer workspace.Close()
	for i := range op.Steps {
		step := &op.Steps[i]
		if step.Kind == "mkdir" {
			parent := ".warigari/staging/" + op.Operation.ID
			if err = s.internalDirectory(workspace, parent); err != nil {
				return domain.Receipt{}, err
			}
			step.From = parent + "/" + step.EntityID
			if err = workspace.Mkdir(step.From, 0700); err != nil {
				return domain.Receipt{}, err
			}
			observation, e := fileops.Inspect(ctx, workspace, step.From)
			if e != nil {
				return domain.Receipt{}, e
			}
			step.Identity = observation.Identity
			step.Evidence = observation.Evidence
		}
		if strings.HasPrefix(step.To, ".warigari/") {
			if err = s.internalDirectory(workspace, path.Dir(step.To)); err != nil {
				return domain.Receipt{}, err
			}
		}
	}
	plannedParents := make(map[string]bool)
	for _, step := range op.Steps {
		for _, p := range []string{path.Dir(step.From), path.Dir(step.To)} {
			if plannedParents[p] {
				continue
			}
			actual, e := fileops.ID(workspace, p)
			if e != nil {
				return domain.Receipt{}, e
			}
			if expected, ok := op.Parents[p]; ok && actual != expected {
				return domain.Receipt{}, domain.Fail("PLAN_STALE", "A file parent changed during execution setup.")
			}
			op.Parents[p] = actual
		}
		if step.Kind == "mkdir" {
			plannedParents[step.To] = true
		}
	}

	if err = s.saveOperation(root, op); err != nil {
		return domain.Receipt{}, err
	}
	if s.Fault != nil {
		if err = s.Fault("file-intent"); err != nil {
			return domain.Receipt{}, operationError(op, err)
		}
	}
	return s.runOperation(ctx, root, view, &op)
}

func (s *Store) runOperation(ctx context.Context, root *os.Root, view View, op *FileOperation) (domain.Receipt, error) {
	if op.Operation.State == "cancelled" {
		return domain.Receipt{}, cancelledFileOperation(*op)
	}
	if op.Operation.DeviceID != view.Snapshot.Local.DeviceID {
		return domain.Receipt{}, domain.Fail("PLAN_DEVICE_MISMATCH", "This operation belongs to another device.")
	}
	workspace, err := s.workspaceForOperation(*op, view.Snapshot)
	if err != nil {
		return domain.Receipt{}, operationError(*op, err)
	}
	defer workspace.Close()
	recordFailure := func(fault *domain.Fault) (domain.Receipt, error) {
		op.Operation.Errors = []domain.Diagnostic{{Code: fault.Code, Message: fault.Message}}
		if saveErr := s.saveOperation(root, *op); saveErr != nil {
			problem := gitProblem(saveErr)
			message := fault.Message + " Could not save the failure to the operation journal (" + problem.Code + "). " + problem.Message
			return domain.Receipt{}, operationError(*op, domain.Fail(fault.Code, message))
		}
		return domain.Receipt{}, operationError(*op, fault)
	}
	stop := func(cause error) (domain.Receipt, error) {
		op.Operation.State = "interrupted"
		now := time.Now().UTC().Format(time.RFC3339Nano)
		op.Operation.Finished = &now
		var fault *domain.Fault
		if !errors.As(cause, &fault) {
			fault = &domain.Fault{Code: "IO_FAILED", Message: "File work stopped; inspect and resume the recorded operation."}
		}
		return recordFailure(fault)
	}
	if err = s.inferStep(workspace, op); err != nil {
		return stop(err)
	}
	anyDone := false
	for _, step := range op.Steps {
		if step.Done {
			anyDone = true
		}
	}
	inspect := op.Plan.File.inspect
	if op.Plan.Command == "repo.bind" {
		inspect = fileops.InspectBinding
	}
	if !anyDone {
		if op.Plan.Command == "repo.bind" {
			if expected := argString(op.Plan.Arguments, "expectedRemote"); expected != "" {
				w, _ := view.Snapshot.Find(op.Plan.Plan.WorkspaceID)
				if w == nil {
					return stop(domain.Fail("PLAN_STALE", "The restore workspace is no longer registered."))
				}
				repo := editRepo(w, argString(op.Plan.Arguments, "repositoryId"))
				if repo == nil {
					return stop(domain.Fail("PLAN_STALE", "The restore repository is no longer registered."))
				}
				gitlab, err := gitLabForRepository(root, *repo)
				if err != nil {
					return stop(err)
				}
				if expected != gitremote.Key(repo.GitHub, gitlab) {
					return stop(domain.Fail("PLAN_STALE", "The registered remote changed after the restore review."))
				}
			}
			if commit := argString(op.Plan.Arguments, "expectedCommit"); commit != "" {
				if err := s.verifyCheckoutCommit(ctx, workspace, argString(op.Plan.Arguments, "relativePath"), commit); err != nil {
					return stop(err)
				}
			}
		}
		for _, check := range op.Plan.File.Checks {
			observed, e := inspect(ctx, workspace, check.Path)
			if e != nil || observed.Identity != check.Identity || observed.Evidence != check.Evidence {
				return stop(domain.Fail("PLAN_STALE", "A source changed before file work began."))
			}
		}
	}
	view, err = s.publishCheckpoint(root, view, op)
	if err != nil {
		return stop(err)
	}
	op.Operation.State = "running"
	op.Operation.Finished = nil
	parents := maps.Clone(op.Parents)
	for index := range op.Steps {
		step := &op.Steps[index]
		if step.Done {
			if step.Kind == "mkdir" {
				parents[step.To] = step.Identity
			}
			continue
		}
		if ctx.Err() != nil {
			return stop(domain.Fail("CANCELLED", "File work was cancelled; completed actions remain recorded."))
		}
		for p, identity := range parents {
			actual, e := fileops.ID(workspace, p)
			if e != nil || actual != identity {
				return stop(domain.Fail("PLAN_STALE", "A recorded parent directory changed or became linked."))
			}
		}
		before, after := "before-file-move", "after-file-move"
		if step.Kind == "purge" {
			before, after = "before-file-purge", "after-file-purge"
		} else {
			observation, e := inspect(ctx, workspace, step.From)
			if e != nil {
				return stop(e)
			}
			if observation.Identity != step.Identity || observation.Evidence != step.Evidence {
				return stop(domain.Fail("PLAN_STALE", "The source tree changed after planning."))
			}
		}
		op.Pending = index
		s.event(op, index, "intent", step.From)
		if err = s.saveOperation(root, *op); err != nil {
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault(before); err != nil {
				return stop(err)
			}
		}
		if step.Kind == "purge" {
			if index != 1 || !op.Steps[0].Done || op.Steps[0].Kind != "discard" ||
				step.From != checkoutDeletionPath(op.Operation.ID, step.EntityID) {
				return stop(domain.Fail("PRECONDITION_FAILED", "Only this operation's staged checkout can be deleted."))
			}
			err = fileops.Purge(ctx, workspace, step.From, parents[path.Dir(step.From)], step.Identity)
		} else {
			err = fileops.Move(workspace, step.From, step.To, step.Identity, parents)
		}
		if err != nil {
			if !anyDone && index == 0 {
				if actual, idErr := fileops.ID(workspace, step.From); idErr == nil && actual == step.Identity {
					op.Operation.State = "failed"
					op.Pending = -1
					now := time.Now().UTC().Format(time.RFC3339Nano)
					op.Operation.Finished = &now
					var fault *domain.Fault
					if !errors.As(err, &fault) {
						fault = &domain.Fault{Code: "IO_FAILED", Message: "File work failed before moving the folder."}
					}
					s.event(op, index, "failed", step.From)
					return recordFailure(fault)
				}
			}
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault(after); err != nil {
				return stop(err)
			}
		}
		step.Done = true
		if step.Kind == "mkdir" {
			parents[step.To] = step.Identity
		}
		op.Pending = -1
		actual := step.To
		if step.Kind == "purge" {
			actual = ""
		}
		s.event(op, index, "succeeded", actual)
		if err = s.saveOperation(root, *op); err != nil {
			return stop(err)
		}
		view, err = s.publishCheckpoint(root, view, op)
		if err != nil {
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault("after-file-checkpoint"); err != nil {
				return stop(err)
			}
		}
	}
	// No filesystem step is repeated to repair a lost metadata-publication reply.
	receipt := domain.Receipt{PlanID: op.Plan.Plan.ID, RequestID: op.RequestID, RequestDigest: op.RequestDigest, Command: op.Plan.Command, WorkspaceID: op.Plan.Plan.WorkspaceID, CatalogRevision: view.Snapshot.CatalogRevision(), LocalRevision: view.Snapshot.Local.Revision, OperationID: op.Operation.ID, ProjectFilesChanged: len(op.Steps) > 0}
	target := domain.Clone(view.Snapshot)
	if err = s.addReceipt(root, &target, receipt); err != nil {
		return stop(err)
	}
	target.Refresh()
	hash := domain.Hash(target)
	if !hasID(op.Accepted, hash) {
		op.Accepted = append(op.Accepted, hash)
	}
	for _, action := range op.Plan.Plan.Actions {
		if actionState(*op, action["id"].(string)) != "succeeded" {
			s.actionEvent(op, action["id"].(string), "intent", "")
		}
	}
	if err = s.saveOperation(root, *op); err != nil {
		return stop(err)
	}
	if err = s.commit(root, view, target); err != nil {
		return stop(err)
	}
	for _, action := range op.Plan.Plan.Actions {
		if actionState(*op, action["id"].(string)) != "succeeded" {
			s.actionEvent(op, action["id"].(string), "succeeded", "")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	op.Operation.State = "succeeded"
	op.Operation.Finished = &now
	op.Operation.Errors = []domain.Diagnostic{}
	if err = s.saveOperation(root, *op); err != nil {
		return domain.Receipt{}, operationError(*op, err)
	}
	return receipt, nil
}

func mustFinishDiscard(op FileOperation) bool {
	return len(op.Steps) == 2 && op.Steps[0].Kind == "discard" && op.Steps[0].Done
}

func (s *Store) Operate(ctx context.Context, id, action string) (map[string]any, error) {
	return s.operate(ctx, id, action, nil)
}

func (s *Store) operate(ctx context.Context, id, action string, visit func([]FileOperation)) (map[string]any, error) {
	result := map[string]any{}
	inspecting := action == "show" || action == "list"
	err := s.locked(ctx, !inspecting, func(root *os.Root) error {
		view, err := s.loadBase(root, true)
		if err != nil {
			return err
		}
		ops, err := s.operations(root)
		if err != nil {
			return err
		}
		if action == "cancel" {
			for i := range ops {
				op := &ops[i]
				if op.Operation.ID != id {
					continue
				}
				if op.Operation.State == "cancelled" || op.Operation.State == "succeeded" {
					result = operationData(*op, ops)
					return nil
				}
				if op.Published || op.Pending >= 0 {
					continue
				}
				done := false
				for _, step := range op.Steps {
					done = done || step.Done
				}
				if !done {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					op.Operation.State = "cancelled"
					op.Operation.Finished = &now
					if err = s.saveOperation(root, *op); err != nil {
						return err
					}
					result = operationData(*op, ops)
					return nil
				}
			}
		}
		recoveryOps := ops
		issues := make(map[string]domain.Diagnostic)
		var unavailable func(string, error)
		if inspecting {
			unavailable = func(opID string, err error) {
				var fault *domain.Fault
				if errors.As(err, &fault) {
					issues[opID] = domain.Diagnostic{Code: fault.Code, Message: fault.Message}
				} else {
					issues[opID] = domain.Diagnostic{Code: "IO_FAILED", Message: "The workspace cannot be opened for recovery."}
				}
				if result["recoveryIssue"] == nil {
					result["recoveryIssue"] = map[string]any{"message": "File operation " + opID + ": " + issues[opID].Message}
				}
			}
		}
		if action != "list" {
			// Recover the selected journal independently of other roots.
			recoveryOps = slices.DeleteFunc(slices.Clone(ops), func(op FileOperation) bool { return op.Operation.ID != id })
		}
		if slices.ContainsFunc(recoveryOps, active) {
			view, err = s.reconcileFiles(root, view, recoveryOps, unavailable)
			if err != nil {
				if !inspecting {
					return err
				}
				result["recoveryIssue"] = map[string]any{"message": err.Error()}
			}
			// Revalidate the journal records saved during recovery before displaying or reusing them.
			ops, err = s.operations(root)
			if err != nil {
				return err
			}
		}
		for i := range ops {
			if issue, ok := issues[ops[i].Operation.ID]; ok {
				ops[i].Operation.Errors = append(ops[i].Operation.Errors, issue)
			}
		}
		if action == "list" {
			if visit != nil {
				visit(ops)
				return nil
			}
			rows := []any{}
			for _, op := range ops {
				rows = append(rows, operationData(op, ops))
			}
			result["operations"] = rows
			return nil
		}
		for i := range ops {
			op := &ops[i]
			if op.Operation.ID != id {
				continue
			}
			if action == "show" {
				result = operationData(*op, ops)
				return nil
			}
			if op.Operation.State == "succeeded" {
				result = operationData(*op, ops)
				return nil
			}
			if action == "cancel" {
				if mustFinishDiscard(*op) {
					return domain.Fail("PRECONDITION_FAILED", "The checkout already left its original path. Resume the permanent deletion to finish it.")
				}
				now := time.Now().UTC().Format(time.RFC3339Nano)
				op.Operation.State = "cancelled"
				op.Operation.Finished = &now
				if err = s.saveOperation(root, *op); err != nil {
					return err
				}
				result = operationData(*op, ops)
				return nil
			}
			if action == "resume" {
				_, err = s.runOperation(ctx, root, view, op)
				if err != nil {
					return err
				}
				result = operationData(*op, ops)
				return nil
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The operation was not found.")
	})
	return result, err
}
func operationData(op FileOperation, ops []FileOperation) map[string]any {
	done := 0
	for _, step := range op.Steps {
		if step.Done {
			done++
		}
	}
	return map[string]any{"operation": op.Operation, "command": op.Plan.Command, "completedSteps": done, "totalSteps": len(op.Steps), "projectFilesChanged": done > 0, "quarantine": quarantineReceipts(op, ops)}
}
