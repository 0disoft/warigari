package storage

import (
	"context"

	"warigari/internal/domain"
)

type RestoreNextAction struct {
	RepositoryID     string `json:"repositoryId"`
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
	review, err := s.ReviewRestore(ctx, workspaceID, revision, ids)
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
