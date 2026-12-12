package storage

import (
	"context"

	"warigari/internal/domain"
)

// RestoreOverview is a read-only view. Its row states do not replace the
// source-specific approvals or the executor's identity and revision checks.
type RestoreOverview struct {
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
	Key          string                 `json:"key"`
	RepositoryID string                 `json:"repositoryId,omitempty"`
	WorkspaceID  string                 `json:"workspaceId,omitempty"`
	Path         string                 `json:"path,omitempty"`
	ActualPath   string                 `json:"actualPath,omitempty"`
	Origin       string                 `json:"origin,omitempty"`
	Remote       string                 `json:"remote,omitempty"`
	SourceID     string                 `json:"sourceId,omitempty"`
	Role         string                 `json:"role,omitempty"`
	Revision     string                 `json:"revision,omitempty"`
	CurrentHead  string                 `json:"currentHead,omitempty"`
	Transport    string                 `json:"transport,omitempty"`
	State        string                 `json:"state"`
	Reason       string                 `json:"reason,omitempty"`
	Problem      *domain.Diagnostic     `json:"problem,omitempty"`
	Checkouts    []SavedRestoreCheckout `json:"checkouts,omitempty"`
	CanClone     bool                   `json:"canClone,omitempty"`
	Next         RestoreNextAction      `json:"next"`
}

func (row *RestorePlacement) setNext(next RestoreNextAction) {
	row.Next = next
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
	next, err := s.nextRestoreActions(ctx, workspaceID, revision, ids, preferredOnly)
	if err != nil {
		return RestoreOverview{}, err
	}
	review := next.Review
	result := RestoreOverview{Source: "selection", WorkspaceID: workspaceID, SelectionRevision: revision,
		CatalogRevision: review.CatalogRevision, LocalRevision: review.LocalRevision,
		ScanComplete: review.ScanComplete, Rows: make([]RestorePlacement, 0, len(review.Projects)), CloneGroups: next.CloneGroups}
	for i, project := range review.Projects {
		path := project.DesiredPath
		if path == "" {
			path = project.PreviousPath
		}
		row := RestorePlacement{Key: project.ID, RepositoryID: project.ID, WorkspaceID: workspaceID,
			Path: path, ActualPath: project.ActualPath, Remote: project.remote,
			Reason: project.Reason, Problem: project.Problem, Checkouts: review.Checkouts[project.CheckoutGroup]}
		row.setNext(next.Actions[i])
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

func (s *Store) ReviewPinnedRestoreOverview(ctx context.Context, workspaceID string, manifest RestoreManifest) (RestoreOverview, error) {
	next, err := s.NextPinnedRestoreActions(ctx, workspaceID, manifest)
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
			Reason: pin.Action, Checkouts: pin.Checkouts, CanClone: pin.CanClone}
		row.setNext(action)
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

func (s *Store) ReviewProfileOverview(ctx context.Context, id string) (RestoreOverview, error) {
	review, err := s.ReviewRestoreProfile(ctx, id)
	if err != nil {
		return RestoreOverview{}, err
	}
	result := RestoreOverview{Source: "profile", ProfileID: id, ProfileRevision: review.Revision, Review: review.Review,
		Rows: make([]RestorePlacement, 0, len(review.Rows))}
	for _, placement := range review.Rows {
		row := RestorePlacement{Key: placement.PlacementID, RepositoryID: placement.PlacementID,
			WorkspaceID: placement.WorkspaceID, Path: placement.Path, Remote: placement.Remote, Origin: placement.Origin,
			SourceID: placement.SourceID, Role: placement.Role, Revision: placement.Commit, Problem: placement.Problem}
		next := RestoreNextAction{RepositoryID: row.RepositoryID, Kind: "attention"}
		switch placement.Action {
		case "reuse":
			next.Kind = "connected"
			row.ActualPath, row.CurrentHead = row.Path, row.Revision
		case "bind":
			next.Kind = "choose-checkout"
			row.ActualPath, row.CurrentHead = row.Path, row.Revision
		case "clone":
			next.Kind = "preview-clone"
		}
		row.setNext(next)
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}
