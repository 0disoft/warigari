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
	NextRegularAt *time.Time           `json:"nextRegularAt,omitempty"`
	NextRetryAt   *time.Time           `json:"nextRetryAt,omitempty"`
	LastAttempt   *storage.CheckRecord `json:"lastAttempt,omitempty"`
	LastSuccess   *storage.CheckRecord `json:"lastSuccess,omitempty"`
	Connection    string               `json:"connection,omitempty"`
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
	s.autoSync.NextRegularAt = &next
	s.autoSync.NextRetryAt = nil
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
	trigger := source
	if source == "retry" {
		source = "interval"
	}
	check := storage.CheckRecord{
		Trigger: trigger, Connection: outcome.Connection,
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
	if !retry.IsZero() && retry.Before(next) {
		s.autoSync.NextRetryAt = &retry
	}
	if check.State == "current" || check.State == "applied" {
		s.autoSync.LastSuccess = &check
	}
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

// catalogView reads the destination after long polling: the worker may have
// observed another connection, even when its process ID has not changed.
func (s *Server) catalogView(ctx context.Context, live autoSyncActivity, detailed bool) autoSyncActivity {
	preference, err := s.app.CatalogAutoUpload(ctx)
	if err != nil {
		preference.Connection = ""
	}
	return scopeCatalogChecks(live, preference.Connection, detailed)
}

func scopeCatalogChecks(live autoSyncActivity, connection string, detailed bool) autoSyncActivity {
	live.Connection = connection
	live.LastAttempt = nil
	live.Checks = append([]storage.CheckRecord(nil), live.Checks...)
	matches := func(c *storage.CheckRecord) bool {
		return c != nil && connection != "" && c.Connection == connection && c.InstanceID == live.InstanceID
	}
	if !matches(live.LastSuccess) {
		live.LastSuccess = nil
	}
	for i := range live.Checks {
		c := &live.Checks[i]
		// Older interval entries could have been timed retries.
		if c.Trigger == "" {
			switch c.Source {
			case "manual", "startup":
				c.Trigger = c.Source
			default:
				c.Trigger = "unknown"
			}
		}
		if !matches(c) {
			continue
		}
		if live.LastAttempt == nil {
			live.LastAttempt = c
		}
		if live.LastSuccess == nil && (c.State == "current" || c.State == "applied") {
			live.LastSuccess = c
		}
	}
	// Do not attribute a retry, error, or success from a different destination
	// to the currently connected repository.
	if live.State != "disabled" && (len(live.Checks) == 0 || !matches(&live.Checks[0])) {
		if live.State != "unconfigured" || connection != "" {
			live.State = "waiting"
		}
		live.NextRetryAt = nil
		live.NextCheckAt = live.NextRegularAt
		live.CatalogAutomationIssue = application.CatalogAutomationIssue{}
	}
	if !detailed {
		live.LastSuccess, live.LastAttempt, live.NextRegularAt, live.NextRetryAt = nil, nil, nil, nil
		live.Connection = ""
		for i, c := range live.Checks {
			live.Checks[i] = c.Legacy()
		}
	}
	return live
}
