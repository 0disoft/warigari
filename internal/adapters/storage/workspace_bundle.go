package storage

import (
	"context"
	"encoding/json"
	"os"
	"slices"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const workspaceBundleFormat = "warigari.workspace-bundle"

type WorkspaceBundle struct {
	Format    string                   `json:"format"`
	Version   int                      `json:"schemaVersion"`
	Workspace domain.WorkspaceTransfer `json:"workspace"`
	Manifest  *RestoreManifest         `json:"manifest,omitempty"`
	GitLab    *GitLabTransfer          `json:"gitlab,omitempty"`
}

type WorkspaceBundleReview struct {
	domain.WorkspaceImportReview
	Pins     int `json:"pins"`
	Mappings int `json:"mappings"`
}

func (s *Store) ExportWorkspaceBundle(ctx context.Context, workspaceID, category string, pins, mappings []string, transport string) (WorkspaceBundle, error) {
	bundle := WorkspaceBundle{Format: workspaceBundleFormat, Version: 1}
	initial, err := s.bundleRevision(ctx)
	if err != nil {
		return bundle, err
	}
	bundle.Workspace, err = s.ExportWorkspace(ctx, workspaceID, category)
	if err != nil {
		return bundle, err
	}
	if len(mappings) != 0 {
		mapping, err := s.ExportGitLabTransfer(ctx, workspaceID, mappings)
		if err != nil {
			return bundle, err
		}
		bundle.GitLab = &mapping
	}
	if len(pins) != 0 {
		manifest, err := s.CaptureRestoreManifestWithTransport(ctx, workspaceID, pins, transport)
		if err != nil {
			return bundle, err
		}
		bundle.Manifest = &manifest
	}
	current, err := s.bundleRevision(ctx)
	if err != nil {
		return bundle, err
	}
	if current != initial {
		return bundle, domain.Fail("PLAN_STALE", "The workspace changed during export. Review the selection again.")
	}
	if bundle.GitLab != nil {
		current, err := s.ExportGitLabTransfer(ctx, workspaceID, mappings)
		if err != nil {
			return bundle, err
		}
		if !slices.Equal(bundle.GitLab.Entries, current.Entries) {
			return bundle, domain.Fail("PLAN_STALE", "A selected GitLab mapping changed during export.")
		}
	}
	raw, err := domain.Encode(bundle)
	if err != nil {
		return bundle, err
	}
	_, _, err = s.decodeWorkspaceBundle(raw)
	return bundle, err
}

func (s *Store) bundleRevision(ctx context.Context) (string, error) {
	var revision string
	err := s.locked(ctx, false, func(data *os.Root) error {
		view, err := s.loadBase(data, false)
		if err == nil && view.Digest != nil {
			revision = *view.Digest
		}
		return err
	})
	return revision, err
}

func (s *Store) decodeWorkspaceBundle(raw []byte) (WorkspaceBundle, domain.Workspace, error) {
	var bundle WorkspaceBundle
	var workspace domain.Workspace
	if err := s.checkDocument("workspace-bundle", raw); err != nil {
		return bundle, workspace, err
	}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return bundle, workspace, domain.Fail("SCHEMA_INVALID", "The workspace bundle could not be decoded.")
	}
	portable, err := domain.Encode(bundle.Workspace)
	if err != nil {
		return bundle, workspace, err
	}
	workspace, err = domain.DecodeWorkspaceTransfer(portable, s.Validator)
	if err != nil {
		return bundle, workspace, err
	}

	paths := domain.WorkspacePaths(workspace)
	repositories := make(map[string]domain.Repository, len(workspace.Repositories))
	for _, repo := range workspace.Repositories {
		repositories[repo.ID] = repo
	}
	gitlab := map[string]string{}
	for id, repo := range repositories {
		if repo.Source != nil && repo.Source.Origin != nil && repo.Source.Origin.Provider == "gitlab" {
			gitlab[id] = repo.Source.Origin.Project
		}
	}
	if bundle.GitLab != nil {
		seen := map[string]bool{}
		for _, entry := range bundle.GitLab.Entries {
			repo, ok := repositories[entry.RepositoryID]
			if !ok || seen[entry.RepositoryID] || repo.GitHub != nil || (gitlab[repo.ID] != "" && gitlab[repo.ID] != entry.Project) || gitremote.Key(nil, entry.Project) == "" ||
				canonicalRestoreRemote("gitlab.com/"+entry.Project) != "gitlab.com/"+entry.Project {
				return bundle, workspace, domain.Fail("SCHEMA_INVALID", "GitLab mappings must be unique and belong to projects in this bundle.")
			}
			seen[entry.RepositoryID] = true
			gitlab[repo.ID] = entry.Project
		}
	}
	seen := map[string]bool{}
	if bundle.Manifest != nil {
		for _, entry := range bundle.Manifest.Entries {
			id := entry.RepositoryID
			if bundle.Manifest.Version == 2 {
				id = entry.PlacementID
			}
			repo, ok := repositories[id]
			if !ok || seen[repo.ID] || entry.Path != paths[repo.ID] || !restoreCommit.MatchString(entry.Revision) || !entry.matchesPlacement(repo) ||
				entry.Remote != gitremote.Key(repo.GitHub, gitlab[repo.ID]) {
				return bundle, workspace, domain.Fail("SCHEMA_INVALID", "Pins must contain a verified full commit, relative path, and matching GitHub identity or included GitLab mapping.")
			}
			seen[repo.ID] = true
		}
	}
	return bundle, workspace, nil
}

func (s *Store) ImportWorkspaceBundle(ctx context.Context, raw []byte, phase, expected string, approved []string) (any, error) {
	bundle, workspace, err := s.decodeWorkspaceBundle(raw)
	if err != nil {
		return nil, err
	}
	switch phase {
	case "structure":
		review, err := s.importWorkspace(ctx, workspace, domain.Digest(raw), expected)
		result := WorkspaceBundleReview{WorkspaceImportReview: review}
		if bundle.Manifest != nil {
			result.Pins = len(bundle.Manifest.Entries)
		}
		if bundle.GitLab != nil {
			result.Mappings = len(bundle.GitLab.Entries)
		}
		return result, err
	case "mappings":
		if bundle.GitLab == nil {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "This bundle has no GitLab mappings.")
		}
		document, err := domain.Encode(bundle.GitLab)
		if err != nil {
			return nil, err
		}
		return s.importGitLabTransfer(ctx, workspace.ID, document, domain.Digest(raw), expected, approved)
	case "checkouts", "checkout-overview":
		if bundle.Manifest == nil {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "This bundle has no pinned checkouts.")
		}
		if phase == "checkout-overview" {
			return s.ReviewPinnedRestoreOverview(ctx, workspace.ID, *bundle.Manifest)
		}
		return s.NextPinnedRestoreActions(ctx, workspace.ID, *bundle.Manifest)
	default:
		return nil, domain.Fail("INVALID_ARGUMENT", "Choose structure, mappings, checkouts, or checkout-overview.")
	}
}
