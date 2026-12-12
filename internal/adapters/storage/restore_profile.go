package storage

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type RestoreProfileList struct {
	Enabled  bool                    `json:"enabled"`
	Profiles []domain.RestoreProfile `json:"profiles"`
}

type RestoreProfileEdit struct {
	Review  string                `json:"review"`
	Profile domain.RestoreProfile `json:"profile"`
	Applied bool                  `json:"applied"`
}

type profilePlacement struct {
	Workspace string
	Repo      domain.Repository
}

func profilePlacements(catalog domain.Catalog) map[string]profilePlacement {
	placements := map[string]profilePlacement{}
	for _, w := range catalog.Workspaces {
		for _, repo := range w.Repositories {
			placements[repo.ID] = profilePlacement{Workspace: w.ID, Repo: repo}
		}
	}
	return placements
}

func profileRemote(placement profilePlacement, pin domain.RestoreProfileEntry) (*domain.ProjectRemote, bool) {
	source := placement.Repo.Source
	if source == nil || source.ID != pin.SourceID || source.Origin == nil {
		return nil, false
	}
	switch pin.Role {
	case "origin":
		return source.Origin, true
	case "upstream":
		return source.Upstream, source.Upstream != nil
	default:
		return nil, false
	}
}

func (s *Store) RestoreProfiles(ctx context.Context) (RestoreProfileList, error) {
	result := RestoreProfileList{Profiles: []domain.RestoreProfile{}}
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		result.Enabled = view.Snapshot.Catalog.Version == 2
		result.Profiles = append(result.Profiles, view.Snapshot.Catalog.Profiles...)
		return nil
	})
	return result, err
}

// EditRestoreProfile appends a revision after comparing an exact preview.
// A rollback creates a new revision with the selected historical content.
func (s *Store) EditRestoreProfile(ctx context.Context, id, name, rollback, expected string, entries []domain.RestoreProfileEntry, appendPins bool) (RestoreProfileEdit, error) {
	return s.editRestoreProfile(ctx, id, name, rollback, expected, entries, appendPins, nil)
}

func (s *Store) editRestoreProfile(ctx context.Context, id, name, rollback, expected string, entries []domain.RestoreProfileEntry, appendPins bool, session *WorkSession) (RestoreProfileEdit, error) {
	var result RestoreProfileEdit
	err := s.locked(ctx, expected != "", func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		if !view.Initialized || view.Snapshot.Catalog.Version != 2 {
			return domain.Fail("SCHEMA_UNSUPPORTED", "Migrate the catalog to version 2 before creating a restore profile.")
		}
		next := view.Snapshot
		next.Catalog = next.Catalog.Canonical()
		name = strings.TrimSpace(name)
		profile := domain.RestoreProfile{ID: domain.StableID("prf", []any{*view.Digest, name})}
		pos := slices.IndexFunc(next.Catalog.Profiles, func(item domain.RestoreProfile) bool { return item.ID == id })
		if id != "" {
			if pos < 0 {
				return domain.Fail("RESOURCE_NOT_FOUND", "The restore profile was not found.")
			}
			profile = next.Catalog.Profiles[pos]
		}
		previous := ""
		if pos >= 0 {
			previous = profile.Current().Revision
		}
		if rollback != "" {
			index := slices.IndexFunc(profile.Revisions, func(r domain.RestoreProfileRevision) bool { return r.Revision == rollback })
			if index < 0 {
				return domain.Fail("RESOURCE_NOT_FOUND", "The requested profile revision was not found.")
			}
			name, entries = profile.Revisions[index].Name, profile.Revisions[index].Entries
		} else {
			if appendPins {
				if pos < 0 {
					return domain.Fail("INVALID_ARGUMENT", "Select a profile before appending placements.")
				}
				entries = append(slices.Clone(profile.Current().Entries), entries...)
			}
			placements := profilePlacements(next.Catalog)
			for _, entry := range entries {
				if _, ok := profileRemote(placements[entry.PlacementID], entry); !ok {
					return domain.Fail("PLAN_STALE", "A placement or its selected repository source is no longer available.")
				}
			}
		}
		for _, other := range next.Catalog.Profiles {
			if other.ID != id && domain.Fold(other.Current().Name) == domain.Fold(name) {
				return domain.Fail("NAME_CONFLICT", "A restore profile already uses this name.")
			}
		}
		profile.Revisions = append(slices.Clone(profile.Revisions), domain.NewRestoreProfileRevision(previous, name, entries))
		if pos >= 0 {
			next.Catalog.Profiles[pos] = profile
		} else {
			next.Catalog.Profiles = append(next.Catalog.Profiles, profile)
		}
		if _, err := s.snapshotBytes(next); err != nil {
			return err
		}
		result = RestoreProfileEdit{Profile: profile, Review: domain.Hash([]any{*view.Digest, profile})}
		if session != nil {
			session.ProfileID, session.Revision = profile.ID, profile.Current().Revision
			result.Review = domain.Hash([]any{"session.save", result.Review, session.Branches})
		}
		if expected == "" {
			return nil
		}
		if expected != result.Review {
			return domain.Fail("PLAN_STALE", "The restore profile update no longer matches the review.")
		}
		if err := s.guardOperations(root); err != nil {
			return err
		}
		if session != nil {
			if err := s.writeWorkSession(root, *session); err != nil {
				return err
			}
		}
		if err := s.commit(root, view, next); err != nil {
			return err
		}
		result.Applied = true
		return nil
	})
	return result, err
}

// RestoreProfilePins imports portable pins from an explicitly selected source.
// Legacy file paths are matched against the current workspace before promotion.
func (s *Store) RestoreProfilePins(ctx context.Context, workspaceID string, manifestJSON, bundleJSON json.RawMessage, saved bool) ([]domain.RestoreProfileEntry, error) {
	var manifest RestoreManifest
	switch {
	case saved:
		selection, err := s.RestoreProjectMetadata(ctx, workspaceID, nil, nil)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(selection.Entries))
		for _, entry := range selection.Entries {
			ids = append(ids, entry.ID)
		}
		manifest, err = s.CaptureRestoreManifest(ctx, workspaceID, ids)
		if err != nil {
			return nil, err
		}
	case len(bundleJSON) != 0:
		bundle, workspace, err := s.decodeWorkspaceBundle(bundleJSON)
		if err != nil {
			return nil, err
		}
		if bundle.Manifest == nil {
			return nil, domain.Fail("INVALID_ARGUMENT", "Choose a workspace bundle that contains pinned checkouts.")
		}
		manifest, workspaceID = *bundle.Manifest, workspace.ID
	default:
		if err := json.Unmarshal(manifestJSON, &manifest); err != nil {
			return nil, domain.Fail("SCHEMA_INVALID", "Choose a valid restore manifest.")
		}
	}
	if err := s.Validator.CheckTyped("restore-manifest", manifest, nil); err != nil {
		return nil, err
	}
	view, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	workspace, _ := view.Snapshot.Find(workspaceID)
	if workspace == nil || view.Snapshot.Catalog.Version != 2 {
		return nil, domain.Fail("SCHEMA_UNSUPPORTED", "Use an existing workspace in a version 2 catalog when importing pins.")
	}
	paths := domain.WorkspacePaths(*workspace)
	repos := make(map[string]domain.Repository, len(workspace.Repositories))
	for _, repo := range workspace.Repositories {
		repos[paths[repo.ID]] = repo
	}
	pins := make([]domain.RestoreProfileEntry, 0, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		repo := repos[entry.Path]
		if !restoreCommit.MatchString(entry.Revision) || repo.Source == nil ||
			entry.Remote != gitremote.ProjectKey(repo.Source.Origin) || !entry.matchesPlacement(repo) {
			return nil, domain.Fail("PLAN_STALE", "An imported pin must match a current placement, its origin, and a full commit.")
		}
		pins = append(pins, domain.RestoreProfileEntry{PlacementID: repo.ID, SourceID: repo.Source.ID, Role: "origin", Commit: entry.Revision})
	}
	return pins, nil
}
