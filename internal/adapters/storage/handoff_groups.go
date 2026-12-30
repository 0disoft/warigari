package storage

import (
	"context"
	"slices"
	"strings"

	"warigari/internal/domain"
)

type HandoffGroup struct {
	ID       string   `json:"batchId"`
	IDs      []string `json:"repositoryIds"`
	Profile  string   `json:"profileId,omitempty"`
	Revision string   `json:"revision,omitempty"`
}

func eligibleSession(row HandoffProject) bool {
	return row.State == "ready" && row.Verified && row.Branch != "" && row.Head != ""
}

// Bind the preview to the selected placements, not their display order.
func sessionGroups(h Handoff) []HandoffGroup {
	rows := make(map[string]HandoffProject, len(h.Projects))
	for _, row := range h.Projects {
		if eligibleSession(row) {
			rows[row.RepositoryID] = row
		}
	}
	var entries []domain.RestoreProfileEntry
	for _, pin := range h.pins {
		if row, ok := rows[pin.PlacementID]; ok && row.Head == pin.Commit && pin.SourceID != "" {
			entries = append(entries, pin)
			delete(rows, pin.PlacementID)
		}
	}
	slices.SortFunc(entries, func(a, b domain.RestoreProfileEntry) int { return strings.Compare(a.PlacementID, b.PlacementID) })
	branches := map[string]string{}
	for _, row := range h.Projects {
		branches[row.RepositoryID] = row.Branch
	}
	groups := []HandoffGroup{}
	for part := range slices.Chunk(entries, gitPlanTargetLimit) {
		group := HandoffGroup{}
		labels := map[string]string{}
		for _, pin := range part {
			group.IDs = append(group.IDs, pin.PlacementID)
			labels[pin.PlacementID] = branches[pin.PlacementID]
		}
		group.ID = sessionBatchIDForPins(part, labels)
		groups = append(groups, group)
	}
	return groups
}

func sessionBatchIDForPins(entries []domain.RestoreProfileEntry, branches map[string]string) string {
	return domain.Hash([]any{entries, branches})
}

func (s *Store) GroupedHandoff(ctx context.Context, ws string, ids []string, transport string) (Handoff, error) {
	view, err := s.healthView(ctx)
	if err != nil {
		return Handoff{}, err
	}
	if w, _ := view.Snapshot.Find(ws); w == nil {
		return Handoff{}, domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace.")
	}
	if view.Snapshot.Catalog.Version != 2 {
		return Handoff{WorkspaceID: ws, Projects: []HandoffProject{}, MigrationRequired: true}, nil
	}
	h, err := s.CheckHandoff(ctx, ws, ids, transport)
	if err != nil {
		return Handoff{}, err
	}
	h.Groups = sessionGroups(h)
	if len(h.Groups) == 0 {
		return h, nil
	}
	after, err := s.healthView(ctx)
	if err != nil {
		return Handoff{}, err
	}
	if domain.Hash(view.Digest) != domain.Hash(after.Digest) {
		return Handoff{}, domain.Fail("PLAN_STALE", "The catalog changed during the handoff check. Check again.")
	}
	profiles := view.Snapshot.Catalog.Profiles
	sessions, err := s.sessionsForProfiles(ctx, view, profiles)
	if err != nil {
		return Handoff{}, err
	}
	revisions := map[string]domain.RestoreProfileRevision{}
	for _, p := range profiles {
		revisions[p.ID] = p.Current()
	}
	matchSavedGroups(&h, sessions, revisions)
	return h, nil
}

func matchSavedGroups(h *Handoff, sessions []WorkSession, revisions map[string]domain.RestoreProfileRevision) {
	byID := map[string]WorkSession{}
	for _, session := range sessions {
		r, ok := revisions[session.ProfileID]
		if !ok || r.Revision != session.Revision {
			continue
		}
		byID[sessionBatchIDForPins(r.Entries, session.Branches)] = session
	}
	for k, g := range h.Groups {
		if session, ok := byID[g.ID]; ok {
			h.Groups[k].Profile = session.ProfileID
			h.Groups[k].Revision = session.Revision
		}
	}
}
