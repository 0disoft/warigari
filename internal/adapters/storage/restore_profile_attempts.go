package storage

import (
	"context"
	"errors"
	"os"

	"warigari/internal/domain"
)

func (s *Store) profileRestoreAttempts(ctx context.Context, profileID string) (map[string]*RestorePlacementAttempt, error) {
	return s.profileAttemptsAt(ctx, profileID, "")
}
func (s *Store) profileAttemptsAt(ctx context.Context, profileID, revision string) (map[string]*RestorePlacementAttempt, error) {
	jobID, err := s.latestRestoreProfileJob(ctx, profileID)
	if err != nil {
		var fault *domain.Fault
		if errors.As(err, &fault) && fault.Code == "RESOURCE_NOT_FOUND" {
			return nil, nil
		}
		return nil, err
	}
	run, err := s.restoreProfileRunFor(ctx, profileID, jobID)
	if err != nil {
		return nil, err
	}
	if revision != "" && run.Revision != revision {
		return nil, nil
	}
	attempts := make(map[string]*RestorePlacementAttempt, len(run.Items))
	err = s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		for _, item := range run.Items {
			last := &RestorePlacementAttempt{State: "remaining", JobID: run.JobID, PlanID: item.PlanID, Path: item.Path}
			switch item.State {
			case "succeeded", "reused":
				last.State = "complete"
			case "running", "interrupted":
				last.State = "needs-review"
				if item.State == "running" {
					last.State = "running"
				}
				if err := s.observeProfileAttempt(root, view.Snapshot, item, last); err != nil {
					return err
				}
			}
			attempts[item.PlacementID] = last
		}
		return nil
	})
	return attempts, err
}

func (s *Store) observeProfileAttempt(root *os.Root, snapshot domain.Snapshot, item RestoreProfileItem, last *RestorePlacementAttempt) error {
	if item.PlanID == "" {
		return nil
	}
	attempt, err := s.restorePlanAttempt(root, item.PlanID, item.WorkspaceID)
	if err != nil {
		var fault *domain.Fault
		if errors.As(err, &fault) && fault.Code == "RESOURCE_NOT_FOUND" {
			// The run still identifies an uncertain execution even if its plan is unavailable.
			return nil
		}
		return err
	}
	if len(attempt.Repositories) != 1 || attempt.Repositories[0] != item.PlacementID ||
		attempt.Command != "repo."+item.Action {
		return domain.Fail("SCHEMA_INVALID", "The restore profile run does not match its placement plan.")
	}
	group, err := s.observeRestoreAttempt(root, snapshot, item.WorkspaceID, attempt, map[string]string{item.PlacementID: item.Path})
	if err != nil {
		return err
	}
	observed := placementAttempt(group, group.Items[0])
	last.OperationID, last.Path = observed.OperationID, observed.Path
	if observed.State == "complete" || observed.State == "remaining" {
		last.State = observed.State
	} else if item.State == "interrupted" && observed.OperationID == "" {
		last.State = "remaining"
	}
	return nil
}
