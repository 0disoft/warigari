package storage

import (
	"context"
	"slices"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

// A portable snapshot supplies comparison data only. It is never a restore
// profile, a filesystem destination or an approval.
type SessionSnapshot struct {
	ProfileID string                        `json:"profileId"`
	Previous  string                        `json:"previous,omitempty"`
	Pins      domain.RestoreProfileRevision `json:"pins"`
	Branches  map[string]string             `json:"branches,omitempty"`
	Origins   map[string]string             `json:"origins"`
}

type SessionComparison struct {
	Snapshot     SessionSnapshot `json:"snapshot"`
	Counts       map[string]int  `json:"counts"`
	BatchID      string          `json:"batchId"`
	SetupID      string          `json:"setupId,omitempty"`
	SetupState   string          `json:"setupState,omitempty"`
	LocalProfile bool            `json:"localProfile"`
}

func (s *Store) CompareSession(ctx context.Context, id, expected, setup string, portable *SessionSnapshot) (RestoreOverview, error) {
	ctx = gitclient.LocalRead(ctx)
	var result RestoreOverview
	view, err := s.healthView(ctx)
	if err != nil {
		return result, err
	}
	var sessionProblem *domain.Diagnostic
	profiles := view.Snapshot.Catalog.Profiles
	pos := slices.IndexFunc(profiles, func(p domain.RestoreProfile) bool { return p.ID == id })
	data := SessionComparison{LocalProfile: pos >= 0, Counts: map[string]int{"matched": 0, "mismatched": 0, "unlinked": 0, "excluded": 0, "unverified": 0}}
	snap := &data.Snapshot
	placements := profilePlacements(view.Snapshot.Catalog)
	stale := domain.Fail("PLAN_STALE", "The session revision changed. Select the current revision and compare again.")
	if portable != nil {
		*snap = *portable
		r := snap.Pins
		if snap.ProfileID != id || len(r.Entries) == 0 || len(r.Entries) > gitPlanTargetLimit || domain.NewRestoreProfileRevision(snap.Previous, r.Name, r.Entries).Revision != r.Revision {
			return result, domain.Fail("SCHEMA_INVALID", "The comparison file does not match its session revision.")
		}
		if pos >= 0 && profiles[pos].Current().Revision != r.Revision {
			return result, stale
		}
	} else {
		if pos < 0 {
			return result, domain.Fail("RESOURCE_NOT_FOUND", "Select a saved session or load its comparison file.")
		}
		p := profiles[pos]
		snap.ProfileID = id
		snap.Pins = p.Current()
		if n := len(p.Revisions); n > 1 {
			snap.Previous = p.Revisions[n-2].Revision
		}
		sessions, e := s.sessionsForProfiles(ctx, view, []domain.RestoreProfile{p})
		if e != nil {
			sessionProblem = gitProblem(e)
		} else if len(sessions) == 1 {
			snap.Branches = sessions[0].Branches
		}
		snap.Origins = map[string]string{}
		for _, pin := range snap.Pins.Entries {
			placement := placements[pin.PlacementID]
			if _, ok := profileRemote(placement, pin); ok {
				snap.Origins[pin.PlacementID] = gitremote.ProjectKey(placement.Repo.Source.Origin)
			}
		}
	}
	if expected != "" && expected != snap.Pins.Revision {
		return result, stale
	}
	data.BatchID = sessionBatchIDForPins(snap.Pins.Entries, snap.Branches)
	if setup != "" {
		record, e := s.comparedSetup(ctx, setup, id, snap.Pins.Revision)
		if e != nil {
			return result, e
		}
		for _, b := range record.Batches {
			if b.Profile == id && b.Revision == snap.Pins.Revision {
				data.SetupID = record.ID
				data.SetupState = b.State
				break
			}
		}
		if data.SetupID == "" {
			return result, domain.Fail("PLAN_STALE", "This setup does not record the selected profile revision. Review setup again or compare without a setup ID.")
		}
	}
	policy, err := s.policy(view)
	if err != nil {
		return result, err
	}
	omitted := map[string]map[string]string{}
	for _, w := range view.Snapshot.Catalog.Workspaces {
		_, l := view.Snapshot.Find(w.ID)
		omitted[w.ID] = policy.omitted(&w, l)
	}
	review := RestoreProfileReview{Revision: snap.Pins.Revision, ProfileID: id, branches: snap.Branches, sessionProblem: sessionProblem}
	paths := profileReviewPaths{}
	locations := map[string]int{}
	outcomes := map[string]string{}
	for _, pin := range snap.Pins.Entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		key := pin.PlacementID
		if _, exists := outcomes[key]; exists {
			return result, domain.Fail("SCHEMA_INVALID", "Duplicate placement in the comparison file.")
		}
		placement := placements[key]
		row := RestoreProfileRow{RestoreProfileEntry: pin, WorkspaceID: placement.Workspace, Action: "conflict"}
		state := "unverified"
		w, l := view.Snapshot.Find(placement.Workspace)
		_, valid := profileRemote(placement, pin)
		switch {
		case !valid || snap.Origins[key] == "" || snap.Origins[key] != gitremote.ProjectKey(placement.Repo.Source.Origin):
			row.Problem = gitProblem(domain.Fail("BINDING_AMBIGUOUS", "Check the catalog placement and remote identity before restoring."))
		case omitted[placement.Workspace][key] != "":
			state = "excluded"
			row.Path = domain.WorkspacePaths(*w)[key]
		case l == nil || l.Root == "":
			state = "unlinked"
			row.Path = domain.WorkspacePaths(*w)[key]
		default:
			var location string
			row, location = s.inspectProfilePlacement(ctx, view, paths, placement, pin, true)
			if prior := review.checkLocation(locations, location, &row); prior >= 0 {
				other := review.Rows[prior].PlacementID
				data.Counts[outcomes[other]]--
				data.Counts["unverified"]++
				outcomes[other] = "unverified"
				break
			}
			b := binding(l, key)
			switch {
			case row.Action == "clone" || row.Action == "bind":
				state = "unlinked"
			case b != nil && row.checkout != nil && objectID.MatchString(row.checkout.head):
				if row.checkout.head != pin.Commit {
					state = "mismatched"
				} else if row.Action == "reuse" {
					state = "matched"
				}
			}
		}
		outcomes[key] = state
		data.Counts[state]++
		review.Rows = append(review.Rows, row)
	}
	var attempts map[string]*RestorePlacementAttempt
	if pos >= 0 {
		attempts, err = s.profileAttemptsAt(ctx, id, snap.Pins.Revision)
		if err != nil {
			return result, err
		}
	}
	current, err := s.healthView(ctx)
	if err != nil {
		return result, err
	}
	latest, err := s.policy(current)
	if err != nil {
		return result, err
	}
	if domain.Hash(current.Digest) != domain.Hash(view.Digest) || latest.Revision != policy.Revision {
		return result, stale
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result = profileOverview(id, review, attempts)
	for k := range result.Rows {
		row := &result.Rows[k]
		row.HandoffState = outcomes[row.RepositoryID]
		if row.HandoffState == "unverified" && row.State == "connected" {
			row.CurrentHead = ""
			row.setNext(RestoreNextAction{Kind: "attention", RepositoryID: row.RepositoryID})
		}
	}
	result.Handoff = &data
	return result, nil
}
