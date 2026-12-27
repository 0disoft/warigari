package storage

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"time"
	"warigari/internal/adapters/fileops"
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
	PurgeStarted  bool              `json:"purgeStarted,omitempty"`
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
	if op.Plan.Command == "trash.purge" && (len(op.Steps) != 2 || op.Steps[0].Kind != "discard" || op.Steps[1].Kind != "purge" || (op.PurgeStarted && !op.Steps[0].Done) || (op.Steps[1].Done && !op.PurgeStarted)) {
		return op, domain.Fail("SCHEMA_INVALID", "Invalid quarantine purge sequence.")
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
			ack, _ := op.Plan.Arguments["acknowledgeRisk"].(bool)
			trash := op.Plan.Command == "trash.purge" && ack && len(op.Plan.File.Manifest) > 0 &&
				op.Plan.File.RestoreOperation == argString(op.Plan.Arguments, "operationId") &&
				op.Plan.File.RestoreEntity == step.EntityID && step.EntityID == argString(op.Plan.Arguments, "entityId") &&
				op.Steps[0].From == quarantinePath(op.Plan.File.RestoreOperation, step.EntityID)
			if (!trash && (op.Plan.Command != "repo.remove-checkout" || !permanent)) || len(op.Steps) != 2 ||
				step.EntityID != op.Plan.File.SelectedID || step.To != destination ||
				op.Steps[0].Kind != "discard" || op.Steps[1].Kind != "purge" ||
				op.Steps[0].Identity != op.Steps[1].Identity ||
				(step.Kind == "purge" && step.From != destination) {
				return op, domain.Fail("SCHEMA_INVALID", "A permanent deletion must target its own staged checkout.")
			}
			if step.Kind == "discard" {
				if err = fileops.Relative(step.From, trash); err != nil {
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
