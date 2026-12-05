package httpui

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"time"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

const (
	autoSyncInterval     = 5 * time.Minute
	autoSyncHistoryLimit = 12
)

type autoSyncCheck struct {
	StartedAt    time.Time `json:"startedAt"`
	FinishedAt   time.Time `json:"finishedAt"`
	State        string    `json:"state"`
	Commit       string    `json:"commit,omitempty"`
	ErrorCode    string    `json:"errorCode,omitempty"`
	ErrorMessage string    `json:"errorMessage,omitempty"`
	InstanceID   string    `json:"instanceId"`
}

type autoSyncActivity struct {
	State            string                      `json:"state"`
	AppliedDownloads int                         `json:"appliedDownloads"`
	InstanceID       string                      `json:"instanceId"`
	Checking         bool                        `json:"checking"`
	NextCheckAt      *time.Time                  `json:"nextCheckAt,omitempty"`
	Checks           []autoSyncCheck             `json:"checks,omitempty"`
	Revisions        *storage.WorkbenchRevisions `json:"revisions,omitempty"`
}

type autoSyncHistory struct {
	Version int             `json:"version"`
	Checks  []autoSyncCheck `json:"checks"`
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

func (s *Server) loadAutoSyncHistory(name string) ([]autoSyncCheck, bool) {
	if s.sessionCache == nil {
		return nil, false
	}
	raw, err := readSessionFile(s.sessionCache, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	var history autoSyncHistory
	if err != nil || json.Unmarshal(raw, &history) != nil || history.Version != 1 || len(history.Checks) > autoSyncHistoryLimit {
		return nil, false
	}
	return history.Checks, true
}

func (s *Server) saveAutoSyncHistory(name string, history []autoSyncCheck) {
	raw, err := json.Marshal(autoSyncHistory{Version: 1, Checks: history})
	if err != nil {
		return
	}
	temporary := ".catalog-checks-" + secret()
	if err := createSessionFile(s.sessionCache, temporary, raw); err != nil {
		return
	}
	defer s.sessionCache.Remove(temporary)
	_ = s.sessionCache.Rename(temporary, name)
}

func (s *Server) triggerAutoSync() {
	select {
	case s.autoSyncTrigger <- struct{}{}:
	default:
	}
}

func (s *Server) runAutoSync(ctx context.Context, interval time.Duration) {
	historyFile := "catalog-checks-" + s.port + ".json"
	history, save := s.loadAutoSyncHistory(historyFile)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	scheduled := time.Now()
	for ctx.Err() == nil {
		started := time.Now().UTC()
		next := scheduled.Add(interval).UTC()
		s.mu.Lock()
		s.autoSync.Checks = history
		s.autoSync.Checking = true
		s.autoSync.NextCheckAt = &next
		s.mu.Unlock()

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
		check := autoSyncCheck{
			StartedAt: started, FinishedAt: time.Now().UTC(), State: outcome.State, Commit: outcome.Commit,
			ErrorCode: errorCode, ErrorMessage: errorMessage, InstanceID: s.instance,
		}
		// Publish a replacement slice so concurrent HTTP responses can encode their snapshot safely.
		history = append([]autoSyncCheck{check}, history[:min(len(history), autoSyncHistoryLimit-1)]...)
		if save {
			s.saveAutoSyncHistory(historyFile, history)
		}
		s.mu.Lock()
		s.autoSync.Checking = false
		s.autoSync.Checks = history
		s.autoSync.State = outcome.State
		if outcome.State == "applied" {
			s.autoSync.AppliedDownloads++
		}
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-s.autoSyncTrigger:
			scheduled = time.Now()
			ticker.Reset(interval)
		case scheduled = <-ticker.C:
		}
	}
}
