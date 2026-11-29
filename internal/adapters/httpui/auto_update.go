package httpui

import (
	"context"
	"fmt"
	"io"
	"time"
)

const archiveUpdateInterval = 15 * time.Minute

type archiveUpdateActivity struct {
	State            string     `json:"state"`
	LastCheckAt      *time.Time `json:"lastCheckAt,omitempty"`
	NextCheckAt      *time.Time `json:"nextCheckAt,omitempty"`
	InstalledVersion string     `json:"installedVersion,omitempty"`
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
	ticker := time.NewTicker(archiveUpdateInterval)
	defer ticker.Stop()
	scheduled := time.Now()
	for ctx.Err() == nil {
		next := scheduled.Add(archiveUpdateInterval).UTC()
		s.mu.Lock()
		s.archiveUpdate.State = "checking"
		s.archiveUpdate.NextCheckAt = &next
		s.mu.Unlock()

		version, err := s.app.AutoUpgradeArchive(ctx)
		if ctx.Err() != nil {
			return
		}
		finished := time.Now().UTC()
		activity := archiveUpdateActivity{State: "checked", LastCheckAt: &finished, NextCheckAt: &next}
		if err != nil {
			activity.State = "failed"
			_, _ = fmt.Fprintf(diagnostics, "Warigari archive update deferred: %v\n", err)
		}
		if version != "" {
			activity.State = "restart-required"
			activity.InstalledVersion = version
			activity.NextCheckAt = nil
			_, _ = fmt.Fprintf(diagnostics, "Warigari %s was installed and will run on the next launch.\n", version)
		}
		s.mu.Lock()
		s.archiveUpdate = activity
		s.mu.Unlock()
		if version != "" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case scheduled = <-ticker.C:
		}
	}
}
