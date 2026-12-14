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

const gitLabTransferFormat = "warigari.gitlab-transfer"

type GitLabTransferEntry struct {
	RepositoryID string `json:"repositoryId"`
	Project      string `json:"project"`
}

type GitLabTransfer struct {
	Format  string                `json:"format"`
	Version int                   `json:"schemaVersion"`
	Entries []GitLabTransferEntry `json:"entries"`
}

type GitLabTransferRow struct {
	GitLabTransferEntry
	Path    string `json:"path"`
	Current string `json:"current"`
	State   string `json:"state"`
}

type GitLabTransferReview struct {
	WorkspaceID string              `json:"workspaceId"`
	Review      string              `json:"review"`
	Entries     []GitLabTransferRow `json:"entries"`
	Applied     []string            `json:"applied"`
}

func (s *Store) ExportGitLabTransfer(ctx context.Context, workspaceID string, ids []string) (GitLabTransfer, error) {
	document := GitLabTransfer{Format: gitLabTransferFormat, Version: 1, Entries: []GitLabTransferEntry{}}
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		workspace, _ := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The export workspace was not found.")
		}
		for _, id := range ids {
			repo := editRepo(workspace, id)
			if repo == nil {
				return domain.Fail("RESOURCE_NOT_FOUND", "A selected project does not belong to the workspace.")
			}
			project, err := gitLabForRepository(root, *repo)
			if err != nil {
				return err
			}
			if project != "" {
				document.Entries = append(document.Entries, GitLabTransferEntry{RepositoryID: id, Project: project})
			}
		}
		if len(document.Entries) == 0 {
			return domain.Fail("RESOURCE_NOT_FOUND", "The selected repositories have no GitLab mappings to export.")
		}
		slices.SortFunc(document.Entries, func(a, b GitLabTransferEntry) int {
			return strings.Compare(a.RepositoryID, b.RepositoryID)
		})
		return s.Validator.CheckTyped("gitlab-transfer", document, nil)
	})
	return document, err
}

func (s *Store) ImportGitLabTransfer(ctx context.Context, workspaceID string, raw []byte, expected string, approved []string) (GitLabTransferReview, error) {
	return s.importGitLabTransfer(ctx, workspaceID, raw, domain.Digest(raw), expected, approved)
}

func (s *Store) importGitLabTransfer(ctx context.Context, workspaceID string, raw []byte, digest, expected string, approved []string) (GitLabTransferReview, error) {
	review := GitLabTransferReview{WorkspaceID: workspaceID, Entries: []GitLabTransferRow{}, Applied: []string{}}
	if err := s.checkDocument("gitlab-transfer", raw); err != nil {
		return review, err
	}
	var document GitLabTransfer
	if err := json.Unmarshal(raw, &document); err != nil {
		return review, domain.Fail("SCHEMA_INVALID", "Invalid GitLab transfer document.")
	}
	seen := map[string]bool{}
	for _, entry := range document.Entries {
		if seen[entry.RepositoryID] || !gitremote.GitLabProject(entry.Project) || entry.Project != strings.ToLower(entry.Project) {
			return review, domain.Fail("SCHEMA_INVALID", "Use unique repository IDs and canonical GitLab.com project paths.")
		}
		seen[entry.RepositoryID] = true
	}
	return s.reviewGitLabTransfer(ctx, workspaceID, document.Entries, digest, expected, approved, "")
}

func (s *Store) reviewGitLabTransfer(ctx context.Context, workspaceID string, entries []GitLabTransferEntry, digest, expected string, approved []string, catalogScope string) (GitLabTransferReview, error) {
	review := GitLabTransferReview{WorkspaceID: workspaceID, Entries: []GitLabTransferRow{}, Applied: []string{}}
	err := s.locked(ctx, expected != "", func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		if catalogScope != "" && catalogScope != domain.Hash(view.Snapshot.Local.Sync) {
			return domain.Fail("PLAN_STALE", "The accepted catalog changed during the GitLab mapping review.")
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Import the workspace catalog before importing its GitLab mappings.")
		}
		paths := domain.WorkspacePaths(*workspace)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return domain.Fail("CANCELLED", "The GitLab import review was cancelled.")
			}
			row := GitLabTransferRow{GitLabTransferEntry: entry, Path: paths[entry.RepositoryID], State: "missing"}
			if repo := editRepo(workspace, entry.RepositoryID); repo != nil {
				if repo.GitHub != nil {
					row.State = "github"
				} else {
					mapping, err := readGitLabMapping(root, repo.ID)
					if err != nil {
						return err
					}
					row.Current = mapping.Project
					shared := gitLabProject(domain.RepositorySourceFor(*repo).Origin)
					switch {
					case shared != "" && shared != row.Project:
						row.State = "checkout-mismatch"
					case catalogScope != "" && !matchesCatalogGitLabCheckout(ctx, local, *repo, row.Path, row.Project):
						row.State = "checkout-mismatch"
					case row.Current == row.Project:
						row.State = "unchanged"
					case catalogScope == "" && !matchesGitLabCheckout(ctx, local, *repo, row.Project):
						row.State = "checkout-mismatch"
					case row.Current != "":
						row.State = "different"
					default:
						row.State = "ready"
					}
				}
			}
			review.Entries = append(review.Entries, row)
		}
		identity := []any{workspaceID, digest, view.Snapshot.CatalogRevision(), view.Snapshot.Local.Revision, review.Entries}
		if catalogScope != "" {
			identity = append(identity, catalogScope)
		}
		review.Review = domain.Hash(identity)
		if expected == "" {
			return nil
		}
		if expected != review.Review {
			return domain.Fail("PLAN_STALE", "The GitLab transfer or device mappings changed. Review them again.")
		}
		var changes []GitLabTransferRow
		for _, id := range approved {
			index := slices.IndexFunc(review.Entries, func(row GitLabTransferRow) bool { return row.RepositoryID == id })
			if index < 0 || !slices.Contains([]string{"ready", "different", "unchanged"}, review.Entries[index].State) {
				return domain.Fail("PLAN_BLOCKED", "An approved mapping is missing or has an unresolved conflict.")
			}
			changes = append(changes, review.Entries[index])
		}
		if slices.ContainsFunc(changes, func(row GitLabTransferRow) bool { return row.State != "unchanged" }) {
			if err := s.guardOperations(root, workspaceID); err != nil {
				return err
			}
		}
		for _, row := range changes {
			if row.State != "unchanged" {
				if err := writeGitLabMapping(root, GitLabMapping{Version: 1, RepositoryID: row.RepositoryID, Project: row.Project}); err != nil {
					return err
				}
			}
			review.Applied = append(review.Applied, row.RepositoryID)
		}
		return nil
	})
	return review, err
}
