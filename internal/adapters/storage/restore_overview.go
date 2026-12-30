package storage

import (
	"context"
	"warigari/internal/adapters/gitclient"

	"warigari/internal/domain"
)

type placementEvidenceKey struct{}

// RestoreOverview is a read-only view. Its row states do not replace the
// source-specific approvals or the executor's identity and revision checks.
type RestoreOverview struct {
	Handoff           *SessionComparison `json:"handoff,omitempty"`
	SessionProblem    *domain.Diagnostic `json:"sessionProblem,omitempty"`
	Source            string             `json:"source"`
	WorkspaceID       string             `json:"workspaceId,omitempty"`
	SelectionRevision string             `json:"selectionRevision,omitempty"`
	CatalogRevision   string             `json:"catalogRevision,omitempty"`
	LocalRevision     string             `json:"localStateRevision,omitempty"`
	ScanComplete      *bool              `json:"scanComplete,omitempty"`
	ProfileID         string             `json:"profileId,omitempty"`
	ProfileRevision   string             `json:"profileRevision,omitempty"`
	Review            string             `json:"review,omitempty"`
	Rows              []RestorePlacement `json:"rows"`
	CloneGroups       [][]string         `json:"cloneGroups,omitempty"`
}

type RestorePlacement struct {
	HandoffState  string                    `json:"handoffState,omitempty"`
	CheckoutHeads map[string]string         `json:"checkoutHeads,omitempty"`
	SavedBranch   string                    `json:"savedBranch,omitempty"`
	Comparison    *gitclient.CommitDistance `json:"comparison,omitempty"`
	Key           string                    `json:"key"`
	RepositoryID  string                    `json:"repositoryId,omitempty"`
	WorkspaceID   string                    `json:"workspaceId,omitempty"`
	Path          string                    `json:"path,omitempty"`
	ActualPath    string                    `json:"actualPath,omitempty"`
	Origin        string                    `json:"origin,omitempty"`
	Remote        string                    `json:"remote,omitempty"`
	SourceID      string                    `json:"sourceId,omitempty"`
	Role          string                    `json:"role,omitempty"`
	Revision      string                    `json:"revision,omitempty"`
	CurrentHead   string                    `json:"currentHead,omitempty"`
	Transport     string                    `json:"transport,omitempty"`
	State         string                    `json:"state"`
	Reason        string                    `json:"reason,omitempty"`
	Problem       *domain.Diagnostic        `json:"problem,omitempty"`
	Checkouts     []SavedRestoreCheckout    `json:"checkouts,omitempty"`
	CanClone      bool                      `json:"canClone,omitempty"`
	Next          RestoreNextAction         `json:"next"`
	Previous      *RestorePlacementAttempt  `json:"previous,omitempty"`
}

// RestorePlacementAttempt describes the last recorded attempt independently
// from what can be verified on disk now.
type RestorePlacementAttempt struct {
	State       string `json:"state"`
	Path        string `json:"path,omitempty"`
	PlanID      string `json:"planId,omitempty"`
	OperationID string `json:"operationId,omitempty"`
	JobID       string `json:"jobId,omitempty"`
}

func (attempt RestorePlacementAttempt) recoveryAction(id string) RestoreNextAction {
	next := RestoreNextAction{RepositoryID: id, OperationID: attempt.OperationID}
	switch attempt.State {
	case "running":
		next.Kind = "wait-for-restore"
	case "needs-review":
		if attempt.OperationID != "" || attempt.JobID != "" {
			next.Kind = "review-recovery"
		}
	}
	return next
}

func placementAttempt(group RestoreProgressGroup, item RestoreProgressItem) RestorePlacementAttempt {
	attempt := RestorePlacementAttempt{State: item.State, Path: item.Path, PlanID: group.PlanID, OperationID: group.OperationID}
	if item.State == "needs-review" && item.recoverable && group.State == "running" {
		attempt.State = "running"
	}
	return attempt
}

func (row *RestorePlacement) setNext(next RestoreNextAction) {
	row.Next = next
	for _, c := range row.Checkouts {
		if !objectID.MatchString(c.head) {
			continue
		}
		if row.CurrentHead == "" && (c.Path == row.ActualPath || (row.ActualPath == "" && len(row.Checkouts) == 1)) {
			row.CurrentHead = c.head
		}
		if len(row.Checkouts) > 1 {
			if row.CheckoutHeads == nil {
				row.CheckoutHeads = map[string]string{}
			}
			row.CheckoutHeads[c.Path] = c.head
		}
	}
	switch next.Kind {
	case "connected":
		row.State = "connected"
	case "choose-checkout":
		row.State = "bind"
	case "preview-clone":
		row.State = "clone"
	default:
		row.State = "attention"
	}
}

func (s *Store) ReviewRestoreOverview(ctx context.Context, workspaceID, revision string, ids []string, preferredOnly bool) (RestoreOverview, error) {
	next, err := s.nextRestoreActions(context.WithValue(ctx, placementEvidenceKey{}, true), workspaceID, revision, ids, preferredOnly)
	if err != nil {
		return RestoreOverview{}, err
	}
	return selectionOverview(workspaceID, revision, next), nil
}

func selectionOverview(workspaceID, revision string, next RestoreNext) RestoreOverview {
	review := next.Review
	result := RestoreOverview{Source: "selection", WorkspaceID: workspaceID, SelectionRevision: revision,
		CatalogRevision: review.CatalogRevision, LocalRevision: review.LocalRevision,
		ScanComplete: review.ScanComplete, Rows: make([]RestorePlacement, 0, len(review.Projects)), CloneGroups: next.CloneGroups}
	previous := make(map[string]*RestorePlacementAttempt)
	for _, group := range next.progress {
		for _, item := range group.Items {
			if group.OperationID == "" && previous[item.ID] != nil {
				continue
			}
			attempt := placementAttempt(group, item)
			previous[item.ID] = &attempt
		}
	}
	for i, project := range review.Projects {
		path := project.DesiredPath
		if path == "" {
			path = project.PreviousPath
		}
		row := RestorePlacement{Key: project.ID, RepositoryID: project.ID, WorkspaceID: workspaceID,
			Path: path, ActualPath: project.ActualPath, Remote: project.remote,
			Reason: project.Reason, Problem: project.Problem, Checkouts: review.Checkouts[project.CheckoutGroup], Previous: previous[project.ID]}
		if project.boundCheckout != nil {
			row.Checkouts = []SavedRestoreCheckout{*project.boundCheckout}
		}
		row.setNext(next.Actions[i])
		result.Rows = append(result.Rows, row)
	}
	return result
}

func (s *Store) ReviewPinnedRestoreOverview(ctx context.Context, workspaceID string, manifest RestoreManifest) (RestoreOverview, error) {
	next, err := s.NextPinnedRestoreActions(context.WithValue(ctx, placementEvidenceKey{}, true), workspaceID, manifest)
	if err != nil {
		return RestoreOverview{}, err
	}
	result := RestoreOverview{Source: "manifest", WorkspaceID: workspaceID, CatalogRevision: next.CatalogRevision,
		LocalRevision: next.LocalRevision, Rows: make([]RestorePlacement, 0, len(next.Entries))}
	for i, pin := range next.Entries {
		action := next.Actions[i]
		if pin.Action == "missing-entry" || pin.Action == "identity-conflict" {
			action.RepositoryID = ""
		}
		row := RestorePlacement{Key: pin.Path, RepositoryID: action.RepositoryID, WorkspaceID: workspaceID,
			Path: pin.Path, ActualPath: pin.ActualPath, Remote: pin.Remote, SourceID: pin.SourceID,
			Revision: pin.Revision, CurrentHead: pin.CurrentHead, Transport: pin.Transport,
			Reason: pin.Action, Problem: pin.problem, Checkouts: pin.Checkouts, CanClone: pin.CanClone, Previous: next.progress[pin.Path]}
		if pin.boundCheckout != nil {
			row.Checkouts = []SavedRestoreCheckout{*pin.boundCheckout}
		}
		if row.Previous != nil {
			if action.Kind != "connected" {
				if recovery := row.Previous.recoveryAction(row.RepositoryID); recovery.Kind != "" {
					action = recovery
				}
			} else if action.OperationID == row.Previous.OperationID && row.Previous.Path != row.Path {
				row.ActualPath, row.CurrentHead = row.Previous.Path, row.Revision
			}
		}
		row.setNext(action)
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

func (s *Store) ReviewProfileOverview(ctx context.Context, id string) (RestoreOverview, error) {
	attempts, err := s.profileRestoreAttempts(ctx, id)
	if err != nil {
		return RestoreOverview{}, err
	}
	review, err := s.reviewRestoreProfile(ctx, id, true)
	if err != nil {
		return RestoreOverview{}, err
	}
	return profileOverview(id, review, attempts), nil
}

func profileOverview(id string, review RestoreProfileReview, attempts map[string]*RestorePlacementAttempt) RestoreOverview {
	result := RestoreOverview{Source: "profile", SessionProblem: review.sessionProblem, ProfileID: id, ProfileRevision: review.Revision, Review: review.Review,
		Rows: make([]RestorePlacement, 0, len(review.Rows))}
	for _, placement := range review.Rows {
		row := RestorePlacement{SavedBranch: review.branches[placement.PlacementID], Comparison: placement.distance, Key: placement.PlacementID, RepositoryID: placement.PlacementID,
			WorkspaceID: placement.WorkspaceID, Path: placement.Path, Remote: placement.Remote, Origin: placement.Origin,
			SourceID: placement.SourceID, Role: placement.Role, Revision: placement.Commit, Problem: placement.Problem, Previous: attempts[placement.PlacementID]}
		next := RestoreNextAction{RepositoryID: row.RepositoryID, Kind: "attention"}
		if placement.checkout != nil {
			row.Checkouts = []SavedRestoreCheckout{*placement.checkout}
			if placement.checkout.head != "" && objectID.MatchString(placement.checkout.head) {
				row.ActualPath, row.CurrentHead = placement.checkout.Path, placement.checkout.head
			}
		}
		switch placement.Action {
		case "reuse":
			next.Kind = "connected"
			if row.CurrentHead == "" {
				row.ActualPath, row.CurrentHead = row.Path, row.Revision
			}
		case "bind":
			next.Kind = "choose-checkout"
			if row.CurrentHead == "" {
				row.ActualPath, row.CurrentHead = row.Path, row.Revision
			}
		case "clone":
			next.Kind = "preview-clone"
		}
		if row.Previous != nil && next.Kind != "connected" {
			if recovery := row.Previous.recoveryAction(row.RepositoryID); recovery.Kind != "" {
				next = recovery
			}
		}
		row.setNext(next)
		result.Rows = append(result.Rows, row)
	}
	return result
}
