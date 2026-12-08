package httpui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

const archiveUpdateInterval = 15 * time.Minute

type archiveUpdateActivity struct {
	State              string     `json:"state"`
	LastCheckAt        *time.Time `json:"lastCheckAt,omitempty"`
	NextCheckAt        *time.Time `json:"nextCheckAt,omitempty"`
	InstalledVersion   string     `json:"installedVersion,omitempty"`
	HistoryWriteFailed bool       `json:"historyWriteFailed,omitempty"`
}

func (s *Server) archiveUpdateStatus() archiveUpdateActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.app.SupportsArchiveUpdates() {
		return archiveUpdateActivity{State: "unsupported"}
	}
	if !s.archiveAutoUpdate {
		return archiveUpdateActivity{State: "disabled"}
	}
	if s.archiveUpdate.State == "" {
		return archiveUpdateActivity{State: "waiting"}
	}
	return s.archiveUpdate
}

func (s *Server) runArchiveUpdates(ctx context.Context, diagnostics io.Writer) {
	s.runArchiveUpdateChecks(ctx, diagnostics, archiveUpdateInterval, s.app.AutoUpgradeArchive)
}

func (s *Server) runArchiveUpdateChecks(ctx context.Context, diagnostics io.Writer, interval time.Duration, upgrade func(context.Context) (updates.Status, error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	scheduled := time.Now()
	source := "startup"
	for ctx.Err() == nil {
		started := time.Now().UTC()
		next := scheduled.Add(interval).UTC()
		s.mu.Lock()
		s.archiveUpdate.State = "checking"
		s.archiveUpdate.NextCheckAt = &next
		s.mu.Unlock()

		status, err := upgrade(ctx)
		finished := time.Now().UTC()
		check := storage.CheckRecord{StartedAt: started, FinishedAt: finished, Source: source, State: status.State,
			InstanceID: s.instance, Version: status.Installed}
		activity := archiveUpdateActivity{State: "checked", LastCheckAt: &finished, NextCheckAt: &next}
		if err != nil {
			activity.State = "failed"
			check.State, check.ErrorCode = "failed", "IO_FAILED"
			check.ErrorMessage = "The automatic archive update check failed."
			var fault *domain.Fault
			if errors.As(err, &fault) {
				check.ErrorCode = fault.Code
			} else if errors.Is(err, context.Canceled) {
				check.ErrorCode = "CANCELLED"
			}
			_, _ = fmt.Fprintf(diagnostics, "Warigari archive update deferred: %v\n", err)
		}
		if status.State == "upgraded" && err == nil {
			activity.State = "restart-required"
			activity.InstalledVersion = status.Installed
			activity.NextCheckAt = nil
			_, _ = fmt.Fprintf(diagnostics, "Warigari %s was installed and will run on the next launch.\n", status.Installed)
		}
		_, saveErr := s.persistCheck(ctx, diagnostics, "archive", check)
		activity.HistoryWriteFailed = saveErr != nil
		s.mu.Lock()
		s.archiveUpdate = activity
		s.mu.Unlock()
		if activity.State == "restart-required" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case scheduled = <-ticker.C:
			source = "interval"
		}
	}
}
