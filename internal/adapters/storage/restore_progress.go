package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"warigari/internal/domain"
)

const restoreAttemptLimit = 1024

type restoreAttempt struct {
	PlanID       string   `json:"planId"`
	OperationID  string   `json:"operationId"`
	Command      string   `json:"command"`
	Repositories []string `json:"repositoryIds"`
	ApprovedAt   string   `json:"approvedAt"`
}

type restoreProgressRecord struct {
	Version           int              `json:"schemaVersion"`
	WorkspaceID       string           `json:"workspaceId"`
	SelectionRevision string           `json:"selectionRevision"`
	Attempts          []restoreAttempt `json:"attempts"`
}

type RestoreProgressGroup struct {
	PlanID      string                `json:"planId"`
	OperationID string                `json:"operationId,omitempty"`
	Command     string                `json:"command"`
	State       string                `json:"state"`
	ObservedAt  string                `json:"observedAt"`
	Items       []RestoreProgressItem `json:"items"`
}

type RestoreProgressItem struct {
	ID          string `json:"repositoryId"`
	Path        string `json:"path"`
	State       string `json:"state"`
	recoverable bool
}

type RestoreProgress struct {
	WorkspaceID       string                 `json:"workspaceId"`
	SelectionRevision string                 `json:"selectionRevision"`
	Groups            []RestoreProgressGroup `json:"groups"`
}

func restoreProgressName(workspaceID, revision string) string {
	return "restore-progress-" + workspaceID + "-" + strings.TrimPrefix(revision, "sha256:") + ".json"
}

func readRestoreProgress(root *os.Root, workspaceID, revision string) (restoreProgressRecord, error) {
	empty := restoreProgressRecord{Version: 1, WorkspaceID: workspaceID, SelectionRevision: revision, Attempts: []restoreAttempt{}}
	if revision == "" || root == nil {
		return empty, nil
	}
	raw, err := read(root, restoreProgressName(workspaceID, revision))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var record restoreProgressRecord
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	invalid := domain.Fail("SCHEMA_INVALID", "The saved restore progress could not be read.")
	if _, err := domain.Parse(raw); err != nil || decoder.Decode(&record) != nil || record.Version != 1 ||
		record.WorkspaceID != workspaceID || record.SelectionRevision != revision || record.Attempts == nil ||
		len(record.Attempts) > restoreAttemptLimit {
		return empty, invalid
	}
	seen := map[string]bool{}
	for _, attempt := range record.Attempts {
		if !planFile.MatchString(attempt.PlanID+".json") || !operationFile.MatchString(attempt.OperationID+".json") ||
			seen[attempt.PlanID] || len(attempt.Repositories) == 0 || len(attempt.Repositories) > gitPlanTargetLimit {
			return empty, invalid
		}
		seen[attempt.PlanID] = true
		if _, err := time.Parse(time.RFC3339Nano, attempt.ApprovedAt); err != nil {
			return empty, invalid
		}
		switch attempt.Command {
		case "repo.bind":
			if len(attempt.Repositories) != 1 {
				return empty, invalid
			}
		case "repo.clone":
			if attempt.OperationID != gitOperationID(attempt.PlanID) {
				return empty, invalid
			}
		default:
			return empty, invalid
		}
		repositories := map[string]bool{}
		for _, id := range attempt.Repositories {
			if !restoreRepositoryID.MatchString(id) || repositories[id] {
				return empty, invalid
			}
			repositories[id] = true
		}
	}
	return record, nil
}

// RecordRestoreApproval saves the association before the existing executor can
// start. Its journal and receipts remain authoritative after a lost response.
func (s *Store) RecordRestoreApproval(ctx context.Context, workspaceID, revision, planID string) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.loadBase(root, true)
		if err != nil {
			return err
		}
		if err := requireApprovedJob(ctx, view.Snapshot.Catalog.Version == 2); err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil || local == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace with a local folder.")
		}
		selection, current, err := readRestoreSelection(root, "restore-projects-"+workspaceID+".json", workspaceID)
		if err != nil {
			return err
		}
		if revision == "" || revision != current {
			return domain.Fail("PLAN_STALE", "The restore selection changed. Review it again.")
		}
		record, err := readRestoreProgress(root, workspaceID, revision)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(record.Attempts, func(attempt restoreAttempt) bool { return attempt.PlanID == planID }) {
			return nil
		}
		attempt, err := s.restorePlanAttempt(root, planID, workspaceID)
		if err != nil {
			return err
		}
		for _, id := range attempt.Repositories {
			if !slices.ContainsFunc(selection.Projects, func(project savedRestoreProject) bool { return project.ID == id }) {
				return domain.Fail("PLAN_BLOCKED", "The restore plan includes a repository outside the saved selection.")
			}
		}
		if len(record.Attempts) == restoreAttemptLimit {
			return domain.Fail("PLAN_BLOCKED", "This restore selection has reached its recorded approval limit. Review a revised selection.")
		}
		attempt.ApprovedAt = time.Now().UTC().Format(time.RFC3339Nano)
		record.Attempts = append(record.Attempts, attempt)
		raw, err := domain.Encode(record)
		if err != nil {
			return err
		}
		return atomic(root, restoreProgressName(workspaceID, revision), raw)
	})
}

func (s *Store) restorePlanAttempt(root *os.Root, planID, workspaceID string) (restoreAttempt, error) {
	blocked := domain.Fail("PLAN_BLOCKED", "Choose a ready bind or clone plan from this workspace.")
	gitPlans, err := s.gitPlans(root)
	if err != nil {
		return restoreAttempt{}, err
	}
	for _, plan := range gitPlans {
		if plan.Plan.ID != planID {
			continue
		}
		if plan.Command != "repo.clone" || plan.Plan.WorkspaceID != workspaceID || plan.Plan.State != "ready" || len(plan.Targets) == 0 {
			return restoreAttempt{}, blocked
		}
		attempt := restoreAttempt{PlanID: planID, OperationID: gitOperationID(planID), Command: plan.Command}
		for _, target := range plan.Targets {
			attempt.Repositories = append(attempt.Repositories, target.Repository.ID)
		}
		return attempt, nil
	}
	plans, err := s.plans(root)
	if err != nil {
		return restoreAttempt{}, err
	}
	for _, plan := range plans {
		if plan.Plan.ID != planID {
			continue
		}
		if plan.Command != "repo.bind" || plan.Plan.WorkspaceID != workspaceID || plan.Plan.State != "ready" || plan.File == nil {
			return restoreAttempt{}, blocked
		}
		id, _ := plan.Arguments["repositoryId"].(string)
		if !restoreRepositoryID.MatchString(id) {
			return restoreAttempt{}, blocked
		}
		return restoreAttempt{PlanID: planID, OperationID: plan.File.OperationID, Command: plan.Command, Repositories: []string{id}}, nil
	}
	return restoreAttempt{}, domain.Fail("RESOURCE_NOT_FOUND", "The reviewed restore plan was not found.")
}

func (s *Store) RestoreProgress(ctx context.Context, workspaceID, revision string) (RestoreProgress, error) {
	return s.restoreProgress(ctx, workspaceID, revision, false)
}

func (s *Store) restoreProgress(ctx context.Context, workspaceID, revision string, requireCurrent bool) (RestoreProgress, error) {
	result := RestoreProgress{WorkspaceID: workspaceID, Groups: []RestoreProgressGroup{}}
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if requireCurrent && (workspace == nil || local == nil) {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace with a local folder.")
		}
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The restore workspace was not found.")
		}
		selection, current, err := readRestoreSelection(root, "restore-projects-"+workspaceID+".json", workspaceID)
		if err != nil {
			return err
		}
		if requireCurrent && revision != current {
			return domain.Fail("PLAN_STALE", "The saved restore selection changed. Reload it before reviewing.")
		}
		if revision == "" {
			revision = current
		}
		result.SelectionRevision = revision
		record, err := readRestoreProgress(root, workspaceID, revision)
		if err != nil {
			return err
		}
		paths := domain.WorkspacePaths(*workspace)
		for _, item := range selection.Projects {
			if paths[item.ID] == "" {
				paths[item.ID] = item.Path
			}
		}
		for _, attempt := range record.Attempts {
			group, err := s.observeRestoreAttempt(root, view.Snapshot, workspaceID, attempt, paths)
			if err != nil {
				return err
			}
			result.Groups = append(result.Groups, group)
		}
		return nil
	})
	return result, err
}

func (s *Store) observeRestoreAttempt(root *os.Root, snapshot domain.Snapshot, workspaceID string, attempt restoreAttempt, paths map[string]string) (RestoreProgressGroup, error) {
	group := RestoreProgressGroup{Command: attempt.Command, PlanID: attempt.PlanID, State: "needs-review", ObservedAt: attempt.ApprovedAt}
	for _, id := range attempt.Repositories {
		group.Items = append(group.Items, RestoreProgressItem{ID: id, Path: paths[id], State: "needs-review"})
	}
	if attempt.Command == "repo.clone" {
		batch, err := s.readGitBatchFile(root, attempt.OperationID)
		if errors.Is(err, os.ErrNotExist) {
			return group, nil
		}
		if err != nil {
			return group, err
		}
		if batch.Plan.Plan.ID != attempt.PlanID || batch.Plan.Plan.WorkspaceID != workspaceID ||
			batch.Plan.Command != attempt.Command || len(batch.Items) != len(group.Items) {
			return group, domain.Fail("SCHEMA_INVALID", "The restore approval does not match the Git journal.")
		}
		observed := s.observeGitBatch(root, &batch)
		if observed != nil {
			var fault *domain.Fault
			if !errors.As(observed, &fault) || (fault.Code != "PATH_CONFLICT" && fault.Code != "PLAN_STALE" && fault.Code != "BINDING_AMBIGUOUS") {
				return group, observed
			}
		}
		group.OperationID, group.ObservedAt = batch.ID, historyTime(batch.Started, batch.Finished)
		complete := 0
		for i, item := range batch.Items {
			if item.EntityID != group.Items[i].ID {
				return group, domain.Fail("SCHEMA_INVALID", "The restore approval does not match the Git selection.")
			}
			group.Items[i].Path = batch.Plan.Targets[i].Path
			switch item.State {
			case "succeeded":
				group.Items[i].State = "complete"
				complete++
			case "failed", "skipped", "cancelled":
				group.Items[i].State = "remaining"
			default:
				group.Items[i].recoverable = true
			}
		}
		switch {
		case complete == len(group.Items):
			group.State = "complete"
		case observed == nil && batch.State == "running":
			group.State = "running"
		case complete > 0:
			group.State = "partial"
		}
		return group, nil
	}
	receipt, err := s.findReceipt(root, snapshot, attempt.PlanID)
	if err != nil {
		return group, err
	}
	name := attempt.OperationID + ".json"
	raw, err := read(root, "operations/"+name)
	if err == nil {
		op, err := s.decodeFileOperation(raw, name, false)
		if err != nil {
			return group, err
		}
		if op.Plan.Plan.ID != attempt.PlanID || op.Operation.WorkspaceID != workspaceID || op.Plan.Command != attempt.Command ||
			op.Plan.Arguments["repositoryId"] != attempt.Repositories[0] {
			return group, domain.Fail("SCHEMA_INVALID", "The restore approval does not match the file journal.")
		}
		group.OperationID, group.ObservedAt = op.Operation.ID, historyTime(op.Operation.Started, op.Operation.Finished)
		group.Items[0].recoverable = active(op)
		if !group.Items[0].recoverable {
			group.Items[0].State = "remaining"
		}
		if actual, _ := op.Plan.Arguments["relativePath"].(string); actual != "" {
			group.Items[0].Path = actual
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return group, err
	}
	if receipt != nil && !receipt.Reverted {
		if receipt.WorkspaceID != workspaceID || receipt.Command != attempt.Command {
			return group, domain.Fail("SCHEMA_INVALID", "The restore approval does not match the file receipt.")
		}
		group.State, group.Items[0].State = "complete", "complete"
	}
	return group, nil
}
