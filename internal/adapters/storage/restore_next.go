package storage

import (
	"context"
	"os"
	"slices"
	"strings"

	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

type RestoreNextAction struct {
	RepositoryID     string `json:"repositoryId,omitempty"`
	Kind             string `json:"kind"`
	AlternativeClone bool   `json:"alternativeClone,omitempty"`
	OperationID      string `json:"operationId,omitempty"`
}

type RestoreNext struct {
	Review      SavedRestoreReview  `json:"review"`
	Actions     []RestoreNextAction `json:"actions"`
	CloneGroups [][]string          `json:"cloneGroups"`
}

// NextRestoreActions interprets the same checkout review and journal evidence
// for callers that need guidance before preparing an ordinary bind or clone plan.
func (s *Store) NextRestoreActions(ctx context.Context, workspaceID, revision string, ids []string) (RestoreNext, error) {
	return s.nextRestoreActions(ctx, workspaceID, revision, ids, false)
}

func (s *Store) NextPreferredRestoreActions(ctx context.Context, workspaceID, revision string, ids []string) (RestoreNext, error) {
	return s.nextRestoreActions(ctx, workspaceID, revision, ids, true)
}

func (s *Store) nextRestoreActions(ctx context.Context, workspaceID, revision string, ids []string, preferredOnly bool) (RestoreNext, error) {
	review, err := s.reviewRestore(ctx, workspaceID, revision, ids, preferredOnly)
	if err != nil {
		return RestoreNext{}, err
	}
	var groups []RestoreProgressGroup
	if revision != "" {
		progress, err := s.RestoreProgress(ctx, workspaceID, revision)
		if err != nil {
			return RestoreNext{}, err
		}
		current, _, err := s.loadRestoreReview(ctx, workspaceID, revision)
		if err != nil {
			return RestoreNext{}, err
		}
		if review.LocalRevision != current.Snapshot.Local.Revision || review.CatalogRevision != current.Snapshot.CatalogRevision() {
			return RestoreNext{}, domain.Fail("PLAN_STALE", "The workspace changed during restore review. Review the selection again.")
		}
		groups = progress.Groups
	}
	actions := restoreNextActions(review, groups)
	if preferredOnly {
		for i := range actions {
			actions[i].AlternativeClone = false
		}
	}
	return RestoreNext{Review: review, Actions: actions, CloneGroups: restoreNextCloneGroups(review, actions)}, nil
}

func restoreNextActions(review SavedRestoreReview, groups []RestoreProgressGroup) []RestoreNextAction {
	recovery := make(map[string]RestoreNextAction)
	for _, group := range groups {
		for _, item := range group.Items {
			// An approval without a journal is not evidence of running work.
			if group.OperationID == "" {
				continue
			}
			delete(recovery, item.ID)
			if item.State != "needs-review" || !item.recoverable {
				continue
			}
			kind := "review-recovery"
			if group.State == "running" {
				kind = "wait-for-restore"
			}
			recovery[item.ID] = RestoreNextAction{RepositoryID: item.ID, Kind: kind, OperationID: group.OperationID}
		}
	}

	result := make([]RestoreNextAction, 0, len(review.Projects))
	for _, row := range review.Projects {
		action := RestoreNextAction{RepositoryID: row.ID, Kind: "attention"}
		switch {
		case row.Action == "connected":
			action.Kind = "connected"
		case recovery[row.ID].Kind != "":
			action = recovery[row.ID]
		case len(review.Checkouts[row.CheckoutGroup]) > 0:
			action.Kind = "choose-checkout"
			action.AlternativeClone = row.ActualPath == ""
		case row.Action == "clone":
			action.Kind = "preview-clone"
		case row.Reason == "conflict":
			action.Kind = "review-placement"
			action.AlternativeClone = row.ActualPath == ""
		case row.Reason == "incomplete":
			action.Kind = "scan-incomplete"
			action.AlternativeClone = row.ActualPath == ""
		}
		result = append(result, action)
	}
	return result
}

func restoreNextCloneGroups(review SavedRestoreReview, actions []RestoreNextAction) [][]string {
	clonable := make(map[string]bool, len(actions))
	for _, action := range actions {
		clonable[action.RepositoryID] = action.Kind == "preview-clone"
	}
	groups := make([][]string, 0, len(review.CloneGroups))
	for _, group := range review.CloneGroups {
		var next []string
		for _, id := range group {
			if clonable[id] {
				next = append(next, id)
			}
		}
		if len(next) != 0 {
			groups = append(groups, next)
		}
	}
	return groups
}

type PinnedRestoreNext struct {
	CatalogRevision string              `json:"catalogRevision"`
	LocalRevision   string              `json:"localStateRevision"`
	Entries         []PinnedRestoreRow  `json:"entries"`
	Actions         []RestoreNextAction `json:"actions"`
}

// NextPinnedRestoreActions adds the shared next-action vocabulary and durable
// clone evidence to a pinned review. It never recovers or starts an operation.
func (s *Store) NextPinnedRestoreActions(ctx context.Context, workspaceID string, manifest RestoreManifest) (PinnedRestoreNext, error) {
	var result PinnedRestoreNext
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return result, err
	}
	result.CatalogRevision, result.LocalRevision = view.Snapshot.CatalogRevision(), view.Snapshot.Local.Revision
	result.Entries, err = s.ReviewPinnedRestore(ctx, workspaceID, manifest)
	if err != nil {
		return result, err
	}
	var batches []GitBatch
	err = s.locked(ctx, false, func(data *os.Root) error {
		current, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		if current.Snapshot.CatalogRevision() != result.CatalogRevision || current.Snapshot.Local.Revision != result.LocalRevision {
			return domain.Fail("PLAN_STALE", "The catalog or local bindings changed during restore review. Review again.")
		}
		batches, err = s.gitBatches(data)
		return err
	})
	if err != nil {
		return result, err
	}

	slices.SortFunc(batches, func(a, b GitBatch) int { return strings.Compare(b.Started, a.Started) })
	_, local := view.Snapshot.Find(workspaceID)
	result.Actions = make([]RestoreNextAction, 0, len(result.Entries))
	for _, row := range result.Entries {
		result.Actions = append(result.Actions, s.pinnedNextAction(ctx, row, workspaceID, local, batches))
	}
	return result, nil
}

func (s *Store) pinnedNextAction(ctx context.Context, row PinnedRestoreRow, workspaceID string, local *domain.LocalWorkspace, batches []GitBatch) RestoreNextAction {
	action := RestoreNextAction{RepositoryID: row.RepositoryID, Kind: "attention"}
	switch row.Action {
	case "reuse":
		action.Kind = "connected"
		return action
	case "missing-entry", "identity-conflict":
		return action
	case "bind":
		action.Kind = "choose-checkout"
		return action
	case "clone":
		action.Kind = "preview-clone"
	default:
		action.Kind = "review-placement"
		action.AlternativeClone = row.Revision != ""
	}
	if recorded, ok := s.pinnedCloneAction(ctx, workspaceID, local, row, batches); ok {
		return recorded
	}
	return action
}

func (s *Store) pinnedCloneAction(ctx context.Context, workspaceID string, local *domain.LocalWorkspace, row PinnedRestoreRow, batches []GitBatch) (RestoreNextAction, bool) {
	for _, batch := range batches {
		if batch.Plan.Plan.WorkspaceID != workspaceID || batch.Plan.Command != "repo.clone" ||
			argString(batch.Plan.Arguments, "expectedRemote") != row.Remote ||
			argString(batch.Plan.Arguments, "checkoutRevision") != row.Revision {
			continue
		}
		for i, item := range batch.Items {
			if item.EntityID != row.RepositoryID {
				continue
			}
			action := RestoreNextAction{RepositoryID: row.RepositoryID, OperationID: batch.ID}
			switch item.State {
			case "succeeded":
				if s.pinnedCloneStillPresent(ctx, local, row, batch.Plan.Targets[i], item) {
					action.Kind = "connected"
					return action, true
				}
			case "running", "pending", "interrupted":
				action.Kind = "review-recovery"
				if batch.State == "running" {
					lease := s.batchLock(batch.ID)
					available, err := lease.TryLock()
					_ = lease.Close()
					if err == nil && !available {
						action.Kind = "wait-for-restore"
					}
				}
				return action, true
			}
			return RestoreNextAction{}, false
		}
	}
	return RestoreNextAction{}, false
}

func (s *Store) pinnedCloneStillPresent(ctx context.Context, local *domain.LocalWorkspace, row PinnedRestoreRow, target GitTarget, item GitItem) bool {
	if !item.Published || item.StageIdentity == "" || target.Path == row.Path || !restoreCommit.MatchString(row.Revision) {
		return false
	}
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return false
	}
	defer root.Close()
	if !verifiedRestoreDirectory(ctx, root, target.Path, domain.Digest([]byte(item.StageIdentity))) {
		return false
	}
	observed, err := discovery.Observe(ctx, root, target.Path)
	return err == nil && observedRemoteMatches(observed, target.Repository, target.GitLab) &&
		s.verifyCheckoutCommit(ctx, root, target.Path, row.Revision) == nil
}
