package application

import (
	"context"
	"time"

	"warigari/internal/adapters/storage"
)

const (
	catalogUploadQuietPeriod = time.Minute
	catalogUploadPoll        = 5 * time.Second
	catalogUploadRetry       = 5 * time.Minute
)

type CatalogUploadActivity struct {
	storage.CatalogAutoUpload
	CatalogAutomationIssue
	State         string     `json:"state"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	Commit        string     `json:"commit,omitempty"`
}

type CatalogUploadSchedule struct {
	revision string
	due      time.Time
	activity CatalogUploadActivity
}

func (schedule *CatalogUploadSchedule) ready(revision string, now time.Time) bool {
	if revision != schedule.revision {
		schedule.revision = revision
		schedule.due = now.Add(catalogUploadQuietPeriod)
	}
	return revision != "" && due(schedule.due, now)
}

func (s *Service) PollCatalogUpload(ctx context.Context, schedule *CatalogUploadSchedule, observe func(CatalogUploadActivity)) time.Time {
	publish := func(activity CatalogUploadActivity) {
		schedule.activity = activity
		observe(activity)
	}
	previous := schedule.activity
	status, err := s.CatalogAutoUpload(ctx)
	if err != nil {
		// An unreadable sample cannot prove the catalog was quiet.
		*schedule = CatalogUploadSchedule{}
		issue := s.InspectCatalogAutomationError(ctx, storage.AutomaticCatalogCheck{}, err)
		previous.State, previous.CatalogAutomationIssue, previous.NextAttemptAt = issue.State, issue, nil
		publish(previous)
		return time.Now().Add(catalogUploadPoll)
	}
	activity := CatalogUploadActivity{CatalogAutoUpload: status, State: "idle"}
	if !status.Enabled || !s.AutoSyncEnabled || !status.HasBase || status.Revision == "" {
		*schedule = CatalogUploadSchedule{}
		switch {
		case !status.Enabled:
			activity.State = "off"
		case !s.AutoSyncEnabled:
			activity.State = "paused"
		case !status.HasBase:
			activity.State = "baseline-required"
		case previous.Connection == status.Connection && (previous.State == "uploaded" || previous.State == "current"):
			activity.State, activity.Commit = previous.State, previous.Commit
		}
		publish(activity)
		return time.Now().Add(catalogUploadPoll)
	}
	now := time.Now().UTC()
	sameRevision := schedule.revision == status.Revision
	if !schedule.ready(status.Revision, now) {
		if !sameRevision {
			deadline := schedule.due
			activity.State, activity.NextAttemptAt = "waiting", &deadline
			publish(activity)
		}
		return earlier(schedule.due, time.Now().Add(catalogUploadPoll))
	}
	activity.State = "uploading"
	publish(activity)
	attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
	result, err := s.AutoUploadCatalog(attempt, status.Revision)
	cancel()
	schedule.due = time.Time{}
	activity.State, activity.Commit = result.State, result.Commit
	if err != nil {
		issue := s.InspectCatalogAutomationError(ctx, result, err)
		activity.State, activity.CatalogAutomationIssue = issue.State, issue
		now = time.Now().UTC()
		switch issue.State {
		case "waiting":
			schedule.due = now.Add(CatalogAutomationRetryDelay)
		case "failed":
			schedule.due = now.Add(catalogUploadRetry)
		}
		if !schedule.due.IsZero() {
			deadline := schedule.due
			activity.NextAttemptAt = &deadline
		}
	}
	publish(activity)
	return earlier(schedule.due, time.Now().Add(catalogUploadPoll))
}
