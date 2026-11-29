package httpui

import (
	"context"
	"time"
)

const autoSyncInterval = 5 * time.Minute

type autoSyncActivity struct {
	State            string `json:"state"`
	AppliedDownloads int    `json:"appliedDownloads"`
	InstanceID       string `json:"instanceId"`
}

func (s *Server) autoSyncStatus() autoSyncActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.autoSync
	status.InstanceID = s.instance
	if !s.app.AutoSyncEnabled {
		status.State = "disabled"
	} else if status.State == "" {
		status.State = "waiting"
	}
	return status
}

func (s *Server) runAutoSync(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(ctx, time.Minute)
		state, err := s.app.AutoDownloadCatalog(attempt)
		cancel()
		if err != nil {
			state = "failed"
		}
		s.mu.Lock()
		s.autoSync.State = state
		if state == "applied" {
			s.autoSync.AppliedDownloads++
		}
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
