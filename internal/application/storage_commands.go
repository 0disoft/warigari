package application

import (
	"context"
	"errors"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func (s *Service) stateStore() (*storage.Store, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.Store != nil {
		return s.Store, nil
	}
	directory := s.resolveDataDirectory().path
	if directory == "" {
		return nil, domain.Fail("PATH_INVALID", "The application data directory cannot be resolved.")
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		return nil, domain.Fail("INTERNAL_ERROR", "Embedded validation contracts cannot be compiled.")
	}
	store, err := storage.New(directory, v)
	if err != nil {
		return nil, err
	}
	s.Store = store
	return store, nil
}
func failResult(id string, err error) Result {
	var operation *storage.OperationError
	if errors.As(err, &operation) {
		result := Failure(id, operation.Fault.Code, operation.Fault.Message)
		result.Data = map[string]any{"operationId": operation.OperationID, "unapplied": true, "projectFilesMayHaveChanged": operation.Partial}
		if operation.Partial {
			result.Status = "partially-succeeded"
			result.Errors = append([]Problem{{Code: "PARTIAL_FAILURE", Message: "The operation stopped after publishing partial work. Inspect its recorded actual paths before resuming."}}, result.Errors...)
		} else if operation.Fault.Code == "CANCELLED" {
			result.Status = "cancelled"
		}
		return result
	}
	var fault *domain.Fault
	if errors.As(err, &fault) {
		result := Failure(id, fault.Code, fault.Message)
		if fault.Code == "CANCELLED" {
			result.Status = "cancelled"
		}
		return result
	}
	return Failure(id, "IO_FAILED", "The local metadata operation could not complete. Existing data was preserved; inspect storage status before retrying.")
}

func storageStatus(ctx context.Context, request Request, store *storage.Store) Result {
	data, err := store.Status(ctx)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, data)
}

func listBackups(ctx context.Context, request Request, store *storage.Store) Result {
	rows, err := store.Backups(ctx)
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, map[string]any{"backups": rows})
}

func restoreStorage(ctx context.Context, request Request, store *storage.Store) Result {
	var expected *string
	if raw, exists := request.Arguments["expectedCurrentDigest"]; exists {
		if value, ok := raw.(string); ok {
			expected = &value
		}
	} else if request.Mode == "execute" {
		return Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview recovery and supply its expectedCurrentDigest before confirming.")
	}
	if request.Mode == "plan" {
		return Failure(request.RequestID, "INVALID_ARGUMENT", "Use dry-run for the byte-digest recovery preview.")
	}
	backupID, _ := request.Arguments["backupId"].(string)
	data, err := store.Restore(ctx, backupID, expected, request.Mode == "execute")
	if err != nil {
		return failResult(request.RequestID, err)
	}
	return Success(request.RequestID, data)
}
