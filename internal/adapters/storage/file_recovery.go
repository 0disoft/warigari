package storage

import (
	"errors"
	"os"
	"path"
	"time"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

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
	if op.Plan.Command == "trash.purge" && canonical != op.Plan.File.Root {
		return nil, domain.Fail("PLAN_STALE", "The recorded workspace path changed.")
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
			if op.Plan.Command == "trash.purge" && !op.PurgeStarted {
				return domain.Fail("PLAN_STALE", "The staged quarantine disappeared before deletion began.")
			}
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
