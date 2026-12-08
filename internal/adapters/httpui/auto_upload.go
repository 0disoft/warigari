package httpui

import (
	"context"
	"errors"
	"net/http"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
)

const (
	catalogUploadQuietPeriod = time.Minute
	catalogUploadPoll        = 5 * time.Second
	catalogUploadRetry       = 5 * time.Minute
)

type catalogUploadActivity struct {
	storage.CatalogAutoUpload
	State         string     `json:"state"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	Commit        string     `json:"commit,omitempty"`
	ErrorCode     string     `json:"errorCode,omitempty"`
}

type catalogUploadSchedule struct {
	revision string
	due      time.Time
}

func (schedule *catalogUploadSchedule) ready(revision string, now time.Time) bool {
	if revision != schedule.revision {
		schedule.revision = revision
		schedule.due = now.Add(catalogUploadQuietPeriod)
	}
	return revision != "" && !schedule.due.IsZero() && !now.Before(schedule.due)
}

func (s *Server) getCatalogUploadActivity() catalogUploadActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.catalogUpload
}

func (s *Server) runCatalogUploads(ctx context.Context) {
	timer := time.NewTicker(catalogUploadPoll)
	defer timer.Stop()
	var schedule catalogUploadSchedule
	for ctx.Err() == nil {
		s.pollCatalogUpload(ctx, &schedule)
		select {
		case <-ctx.Done():
			return
		case <-s.catalogUploadChanged:
		case <-timer.C:
		}
	}
}

func (s *Server) pollCatalogUpload(ctx context.Context, schedule *catalogUploadSchedule) {
	publish := func(activity catalogUploadActivity) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.catalogUpload = activity
	}
	previous := s.getCatalogUploadActivity()
	status, err := s.app.CatalogAutoUpload(ctx)
	if err != nil {
		// An unreadable sample cannot prove the catalog was quiet.
		*schedule = catalogUploadSchedule{}
		previous.State, previous.ErrorCode, previous.NextAttemptAt = "failed", catalogUploadErrorCode(err), nil
		publish(previous)
		return
	}
	activity := catalogUploadActivity{CatalogAutoUpload: status, State: "idle"}
	if !status.Enabled || !s.app.AutoSyncEnabled || !status.HasBase || status.Revision == "" {
		*schedule = catalogUploadSchedule{}
		switch {
		case !status.Enabled:
			activity.State = "off"
		case !s.app.AutoSyncEnabled:
			activity.State = "paused"
		case !status.HasBase:
			activity.State = "baseline-required"
		case previous.Connection == status.Connection && previous.State == "uploaded":
			activity.State, activity.Commit = previous.State, previous.Commit
		}
		publish(activity)
		return
	}
	now := time.Now().UTC()
	sameRevision := schedule.revision == status.Revision
	if !schedule.ready(status.Revision, now) {
		if sameRevision && (schedule.due.IsZero() || previous.State == "failed") {
			return
		}
		due := schedule.due
		activity.State, activity.NextAttemptAt = "waiting", &due
		publish(activity)
		return
	}
	activity.State = "uploading"
	publish(activity)
	attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
	result, err := s.app.AutoUploadCatalog(attempt, status.Revision)
	cancel()
	schedule.due = time.Time{}
	activity.State, activity.Commit = result.State, result.Commit
	if err != nil {
		activity.State, activity.ErrorCode = "failed", catalogUploadErrorCode(err)
		now = time.Now().UTC()
		switch activity.ErrorCode {
		case "PLAN_STALE", "STATE_LOCKED":
			schedule.due = now.Add(catalogUploadQuietPeriod)
		default:
			schedule.due = now.Add(catalogUploadRetry)
		}
		due := schedule.due
		activity.NextAttemptAt = &due
	}
	publish(activity)
}

func catalogUploadErrorCode(err error) string {
	var fault *domain.Fault
	if errors.As(err, &fault) {
		return fault.Code
	}
	return "IO_FAILED"
}

func (s *Server) catalogAutoUploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		s.fail(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", "Use PUT to update automatic catalog upload.")
		return
	}
	var body struct {
		Connection string `json:"connection"`
		Enabled    *bool  `json:"enabled"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	if body.Connection == "" || body.Enabled == nil {
		s.fail(w, http.StatusBadRequest, "INVALID_ARGUMENT", "Supply the observed catalog connection and automatic upload setting.")
		return
	}
	status, err := s.app.SetCatalogAutoUpload(r.Context(), body.Connection, *body.Enabled)
	if err != nil {
		code := catalogUploadErrorCode(err)
		message := "The automatic catalog upload setting could not be saved."
		var fault *domain.Fault
		if errors.As(err, &fault) {
			message = fault.Message
		}
		s.writeCommandResult(w, application.Failure(application.ID("req"), code, message))
		return
	}
	select {
	case s.catalogUploadChanged <- struct{}{}:
	default:
	}
	s.write(w, http.StatusOK, application.Success(application.ID("req"), status))
}
