package storage

import (
	"context"
	"os"
	"slices"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

type Handoff struct {
	Groups            []HandoffGroup   `json:"groups,omitempty"`
	MigrationRequired bool             `json:"migrationRequired,omitempty"`
	WorkspaceID       string           `json:"workspaceId"`
	Projects          []HandoffProject `json:"projects"`
	pins              []domain.RestoreProfileEntry
}
type HandoffProject struct {
	RepositoryID string             `json:"repositoryId"`
	Path         string             `json:"path"`
	State        string             `json:"state"`
	Branch       string             `json:"branch,omitempty"`
	Head         string             `json:"head,omitempty"`
	Upstream     *string            `json:"upstream,omitempty"`
	Incoming     *int               `json:"incoming,omitempty"`
	Outgoing     *int               `json:"outgoing,omitempty"`
	Dirty        *bool              `json:"dirty,omitempty"`
	Verified     bool               `json:"verified"`
	Problem      *domain.Diagnostic `json:"problem,omitempty"`
}

func (s *Store) CheckHandoff(ctx context.Context, workspace string, ids []string, transport string) (Handoff, error) {
	result := Handoff{WorkspaceID: workspace, Projects: []HandoffProject{}}
	if len(ids) == 0 {
		view, _, err := s.loadRestoreReview(ctx, workspace, "")
		if err != nil {
			return result, err
		}
		w, local := view.Snapshot.Find(workspace)
		bindings := bindingsByID(local)
		for _, repo := range w.Repositories {
			if b := bindings[repo.ID]; b != nil && !b.Orphaned {
				ids = append(ids, repo.ID)
			}
		}
		if len(ids) == 0 {
			return result, nil
		}
	}
	if len(ids) > setupProjectLimit {
		return result, domain.Fail("INVALID_ARGUMENT", "Select up to 2048 linked projects for handoff.")
	}
	if len(ids) > gitPlanTargetLimit {
		before, err := s.healthView(ctx)
		if err != nil {
			return result, err
		}
		for chunk := range slices.Chunk(ids, gitPlanTargetLimit) {
			part, err := s.CheckHandoff(ctx, workspace, chunk, transport)
			if err != nil {
				return result, err
			}
			result.Projects = append(result.Projects, part.Projects...)
			result.pins = append(result.pins, part.pins...)
		}
		after, err := s.healthView(ctx)
		if err != nil {
			return result, err
		}
		if domain.Hash(before.Digest) != domain.Hash(after.Digest) {
			return Handoff{}, domain.Fail("PLAN_STALE", "Workspace changed between handoff checks.")
		}
		return result, nil
	}
	result.Projects = make([]HandoffProject, len(ids))
	report, err := s.captureRestore(ctx, workspace, ids, transport, &result)
	if err != nil {
		return result, err
	}
	for i, item := range report.Projects {
		if result.Projects[i].RepositoryID == "" {
			result.Projects[i] = HandoffProject{RepositoryID: item.RepositoryID, Path: item.Path, State: "unknown", Problem: item.Problem}
		}
	}
	for _, pin := range report.Manifest.Entries {
		result.pins = append(result.pins, domain.RestoreProfileEntry{PlacementID: pin.PlacementID, SourceID: pin.SourceID, Role: "origin", Commit: pin.Revision})
	}
	return result, nil
}

func (s *Store) handoffObservation(ctx context.Context, root *os.Root, check restoreCaptureCheck, proof error) HandoffProject {
	row := HandoffProject{RepositoryID: check.repo.ID, Path: check.binding.ActualPath, State: "unknown", Problem: gitProblem(proof)}
	identity, err := fileops.ID(root, row.Path)
	if err != nil || !matchesNativeDirectoryIdentity(check.binding, identity) {
		row.Problem = gitProblem(domain.Fail("PLAN_STALE", "The checkout changed during handoff."))
		return row
	}
	st, err := s.gitSafe(ctx, root, GitTarget{Repository: check.repo, GitLab: check.gitlab, Path: row.Path, Identity: identity})
	if st.Head == "" || st.Head != check.pin.Revision {
		if err == nil {
			err = domain.Fail("PLAN_STALE", "The checkout changed during handoff.")
		}
		row.Problem = gitProblem(err)
		return row
	}
	row.Dirty, row.Head, row.Upstream, row.Incoming, row.Outgoing = &st.Dirty, st.Head, st.Upstream, st.Incoming, st.Outgoing
	if st.Branch != nil {
		row.Branch = *st.Branch
	}
	row.Verified = proof == nil
	if row.Problem == nil {
		row.Problem = gitProblem(err)
	}
	switch {
	case st.Dirty:
		row.State = "dirty"
	case err != nil:
		row.State = "unknown"
	case st.Incoming != nil && st.Outgoing != nil && *st.Incoming > 0 && *st.Outgoing > 0:
		row.State = "diverged"
	case proof == nil:
		row.State = "ready"
	case gitProblemCode(proof) == "RESOURCE_NOT_FOUND" && st.Outgoing != nil && *st.Outgoing > 0:
		row.State = "unpublished"
	}
	return row
}
