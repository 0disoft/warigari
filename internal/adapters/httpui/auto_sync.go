package httpui

import (
	"context"
	"fmt"
	"io"
	"time"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

const autoSyncInterval = 5 * time.Minute

type autoSyncActivity struct {
	application.CatalogAutomationIssue
	Upload             application.CatalogUploadActivity `json:"upload"`
	State              string                            `json:"state"`
	AppliedDownloads   int                               `json:"appliedDownloads"`
	InstanceID         string                            `json:"instanceId"`
	Checking           bool                              `json:"checking"`
	NextCheckAt        *time.Time                        `json:"nextCheckAt,omitempty"`
	Checks             []storage.CheckRecord             `json:"checks,omitempty"`
	Revisions          *storage.WorkbenchRevisions       `json:"revisions,omitempty"`
	HistoryWriteFailed bool                              `json:"historyWriteFailed,omitempty"`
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
	saved, err := s.app.ReadCheckHistory(ctx)
	history := saved.Catalog
	s.mu.Lock()
	s.autoSync.Checks = history
	s.autoSync.HistoryWriteFailed = err != nil
	s.mu.Unlock()
	tracedInterval := false
	var uploadSchedule application.CatalogUploadSchedule
	application.RunCatalogSchedule(ctx, interval, s.app.AutoSyncEnabled, s.autoSyncTrigger, s.catalogUploadChanged,
		func(source string, next time.Time) time.Time {
			traceCheck := s.loginTrace != nil && (source == "startup" || (source == "interval" && !tracedInterval))
			if traceCheck && source == "interval" {
				tracedInterval = true
			}
			var retry time.Time
			history, retry = s.checkCatalog(ctx, diagnostics, history, source, next, traceCheck)
			return retry
		},
		func() time.Time {
			return s.app.PollCatalogUpload(ctx, &uploadSchedule, func(activity application.CatalogUploadActivity) {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.catalogUpload = activity
			})
		})
}

func (s *Server) checkCatalog(ctx context.Context, diagnostics io.Writer, history []storage.CheckRecord, source string, next time.Time, traceCheck bool) ([]storage.CheckRecord, time.Time) {
	started := time.Now().UTC()
	next = next.UTC()
	s.mu.Lock()
	s.autoSync.Checks = history
	s.autoSync.Checking = true
	s.autoSync.NextCheckAt = &next
	s.mu.Unlock()

	if traceCheck {
		s.loginTrace.record(started, "catalog-"+source+"-started", "")
	}
	attempt, cancel := context.WithTimeout(ctx, time.Minute)
	outcome, err := s.app.AutoDownloadCatalog(attempt)
	cancel()
	issue := application.CatalogAutomationIssue{}
	var retry time.Time
	if err != nil {
		issue = s.app.InspectCatalogAutomationError(ctx, outcome, err)
		outcome.State = issue.State
		if issue.State == "waiting" {
			retry = time.Now().UTC().Add(application.CatalogAutomationRetryDelay)
		}
	}
	// A timed retry is an interval check in the existing history contract.
	// The login trace still records only the first regular five-minute check.
	if source == "retry" {
		source = "interval"
	}
	check := storage.CheckRecord{
		StartedAt: started, FinishedAt: time.Now().UTC(), State: outcome.State, Commit: outcome.Commit,
		ErrorCode: issue.ErrorCode, ErrorMessage: issue.Message, InstanceID: s.instance, Source: source,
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
	nextCheck := next
	if !retry.IsZero() && retry.Before(next) {
		nextCheck = retry
	}
	s.mu.Lock()
	s.autoSync.Checking = false
	s.autoSync.Checks = history
	s.autoSync.State = outcome.State
	s.autoSync.CatalogAutomationIssue = issue
	s.autoSync.NextCheckAt = &nextCheck
	s.autoSync.HistoryWriteFailed = saveErr != nil
	if outcome.State == "applied" {
		s.autoSync.AppliedDownloads++
	}
	s.mu.Unlock()
	return history, retry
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
