package storage

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"
	"warigari/internal/domain"
)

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
					result = operationData(*op, indexReceipts(ops))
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
					result = operationData(*op, indexReceipts(ops))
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
			index := indexReceipts(ops)
			rows := []any{}
			for _, op := range ops {
				rows = append(rows, operationData(op, index))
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
				result = operationData(*op, indexReceipts(ops))
				return nil
			}
			if op.Operation.State == "succeeded" {
				result = operationData(*op, indexReceipts(ops))
				return nil
			}
			if action == "cancel" {
				if mustFinishDiscard(*op) {
					return domain.Fail("PRECONDITION_FAILED", "The selected directory has already moved to deletion staging. Resume the permanent deletion to finish it.")
				}
				now := time.Now().UTC().Format(time.RFC3339Nano)
				op.Operation.State = "cancelled"
				op.Operation.Finished = &now
				if err = s.saveOperation(root, *op); err != nil {
					return err
				}
				result = operationData(*op, indexReceipts(ops))
				return nil
			}
			if action == "resume" {
				_, err = s.runOperation(ctx, root, view, op)
				if err != nil {
					return err
				}
				result = operationData(*op, indexReceipts(ops))
				return nil
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The operation was not found.")
	})
	return result, err
}
func operationData(op FileOperation, ops receiptIndex) map[string]any {
	done := 0
	for _, step := range op.Steps {
		if step.Done {
			done++
		}
	}
	return map[string]any{"operation": op.Operation, "command": op.Plan.Command, "completedSteps": done, "totalSteps": len(op.Steps), "projectFilesChanged": done > 0, "quarantine": quarantineReceipts(op, ops)}
}
