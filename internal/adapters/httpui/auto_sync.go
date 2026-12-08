package httpui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

const autoSyncInterval = 5 * time.Minute

type autoSyncActivity struct {
	Upload             catalogUploadActivity       `json:"upload"`
	State              string                      `json:"state"`
	AppliedDownloads   int                         `json:"appliedDownloads"`
	InstanceID         string                      `json:"instanceId"`
	Checking           bool                        `json:"checking"`
	NextCheckAt        *time.Time                  `json:"nextCheckAt,omitempty"`
	Checks             []storage.CheckRecord       `json:"checks,omitempty"`
	Revisions          *storage.WorkbenchRevisions `json:"revisions,omitempty"`
	HistoryWriteFailed bool                        `json:"historyWriteFailed,omitempty"`
}

func (s *Server) autoSyncStatus() autoSyncActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.autoSync
	status.InstanceID = s.instance
	status.Upload = s.catalogUpload
	if !s.app.AutoSyncEnabled {
		status.State = "disabled"
	} else if status.State == "" {
		status.State = "waiting"
	}
	return status
}

func (s *Server) triggerAutoSync() {
	select {
	case s.autoSyncTrigger <- struct{}{}:
	default:
	}
}

func (s *Server) runAutoSync(ctx context.Context, interval time.Duration, diagnostics io.Writer) {
	saved, _ := s.app.ReadCheckHistory(ctx)
	history := saved.Catalog
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	scheduled := time.Now()
	source := "startup"
	tracedInterval := false
	for ctx.Err() == nil {
		started := time.Now().UTC()
		next := scheduled.Add(interval).UTC()
		s.mu.Lock()
		s.autoSync.Checks = history
		s.autoSync.Checking = true
		s.autoSync.NextCheckAt = &next
		s.mu.Unlock()

		traceCheck := s.loginTrace != nil && (source == "startup" || (source == "interval" && !tracedInterval))
		if traceCheck {
			tracedInterval = source == "interval"
			s.loginTrace.record(started, "catalog-"+source+"-started", "")
		}
		attempt, cancel := context.WithTimeout(ctx, time.Minute)
		outcome, err := s.app.AutoDownloadCatalog(attempt)
		cancel()
		var errorCode, errorMessage string
		if err != nil {
			outcome.State = "failed"
			var fault *domain.Fault
			if errors.As(err, &fault) {
				errorCode = fault.Code
				errorMessage = fault.Message
			} else {
				errorCode = "IO_FAILED"
				errorMessage = "Automatic catalog check failed."
			}
		}
		check := storage.CheckRecord{
			StartedAt: started, FinishedAt: time.Now().UTC(), State: outcome.State, Commit: outcome.Commit,
			ErrorCode: errorCode, ErrorMessage: errorMessage, InstanceID: s.instance, Source: source,
		}
		if traceCheck {
			s.loginTrace.recordCatalog(check)
		}
		var saveErr error
		if check.State != "unconfigured" {
			saved, err := s.persistCheck(ctx, diagnostics, "catalog", check)
			saveErr = err
			if saveErr == nil {
				history = saved.Catalog
			}
		}
		if check.State == "unconfigured" || saveErr != nil {
			// An unconfigured worker must not initialize device metadata. Keep
			// the live observation available for this session.
			history = append([]storage.CheckRecord{check}, history[:min(len(history), storage.CheckHistoryLimit-1)]...)
		}
		s.mu.Lock()
		s.autoSync.Checking = false
		s.autoSync.Checks = history
		s.autoSync.State = outcome.State
		s.autoSync.HistoryWriteFailed = saveErr != nil
		if outcome.State == "applied" {
			s.autoSync.AppliedDownloads++
		}
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-s.autoSyncTrigger:
			source = "manual"
			scheduled = time.Now()
			ticker.Reset(interval)
		case scheduled = <-ticker.C:
			source = "interval"
		}
	}
}

func (s *Server) persistCheck(ctx context.Context, diagnostics io.Writer, kind string, check storage.CheckRecord) (storage.CheckHistory, error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	history, err := s.app.AppendCheck(saveCtx, kind, check)
	if err != nil {
		_, _ = fmt.Fprintf(diagnostics, "Warigari could not save the %s check history: %v\n", kind, err)
	}
	return history, err
}
