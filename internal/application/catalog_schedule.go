package application

import (
	"context"
	"errors"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

const CatalogAutomationRetryDelay = time.Minute

// RunCatalogSchedule serializes background transfers for one local data profile.
// The storage layer still arbitrates manual operations and other processes.
func RunCatalogSchedule(ctx context.Context, interval time.Duration, enabled bool, checkRequested, uploadChanged <-chan struct{}, check func(source string, next time.Time) time.Time, upload func() time.Time) {
	now := time.Now()
	var scheduled, retry time.Time
	if enabled {
		scheduled = now
	}
	uploadAt := now
	startup, manual := enabled, false
	timer := time.NewTimer(0)
	defer timer.Stop()
	for ctx.Err() == nil {
		select {
		case <-checkRequested:
			manual = enabled
		default:
		}
		select {
		case <-uploadChanged:
			uploadAt = time.Now()
		default:
		}
		now = time.Now()
		source := ""
		switch {
		case due(scheduled, now):
			source = "interval"
			if startup {
				source, startup = "startup", false
			}
			scheduled = now.Add(interval)
		case manual:
			source = "manual"
			scheduled = now.Add(interval)
		case due(retry, now):
			source = "retry"
		}
		if source != "" {
			manual = false
			retry = check(source, scheduled)
			// A download can change the accepted baseline before an upload.
			uploadAt = time.Now()
		}
		now = time.Now()
		if due(uploadAt, now) && !due(scheduled, now) && !due(retry, now) && ctx.Err() == nil {
			uploadAt = upload()
		}
		next := earlier(earlier(scheduled, retry), uploadAt)
		timer.Reset(time.Until(next))
		select {
		case <-ctx.Done():
			return
		case <-checkRequested:
			manual = enabled
		case <-uploadChanged:
			uploadAt = time.Now()
		case <-timer.C:
		}
	}
}

func due(deadline, now time.Time) bool {
	return !deadline.IsZero() && !deadline.After(now)
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

type CatalogAutomationIssue struct {
	ErrorCode   string                `json:"errorCode,omitempty"`
	OperationID string                `json:"operationId,omitempty"`
	Recovery    *storage.SyncRecovery `json:"recovery,omitempty"`
	State       string                `json:"-"`
	Message     string                `json:"-"`
}

// InspectCatalogAutomationError reads existing transfer evidence after an
// automatic attempt. It does not replay an operation or contact the remote.
func (s *Service) InspectCatalogAutomationError(ctx context.Context, result storage.AutomaticCatalogCheck, err error) CatalogAutomationIssue {
	issue := CatalogAutomationIssue{State: "failed", ErrorCode: "IO_FAILED", Message: "Automatic catalog transfer failed."}
	var fault *domain.Fault
	if errors.As(err, &fault) {
		issue.ErrorCode, issue.Message = fault.Code, fault.Message
	}
	switch issue.ErrorCode {
	case "STATE_LOCKED", "PLAN_STALE":
		issue.State = "waiting"
	case "INTERRUPTED":
		issue.State = "blocked"
	}
	id := result.OperationID
	var operation *storage.OperationError
	if id == "" && errors.As(err, &operation) {
		id = operation.OperationID
	}
	if id == "" {
		return issue
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	store, storeErr := s.stateStore()
	if storeErr != nil {
		return issue
	}
	transfers, readErr := store.SyncTransfers(readCtx, id)
	if readErr != nil || len(transfers) != 1 {
		return issue
	}
	transfer := transfers[0]
	if transfer.Recovery.NextAction == "none" {
		return issue
	}
	issue.OperationID, issue.Recovery = id, &transfer.Recovery
	if transfer.Operation.State == "interrupted" || (result.OperationID != "" && transfer.Recovery.NextAction == "verify-and-resume") {
		issue.State = "blocked"
	}
	return issue
}
