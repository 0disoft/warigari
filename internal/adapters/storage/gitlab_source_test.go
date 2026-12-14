package storage

import (
	"context"
	"os"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestGitLabSharedSourceConflictRequiresReviewAndCanBeCleared(t *testing.T) {
	ctx := t.Context()
	s, _, workspaceID := registeredFixture(t)
	const shared = "group/shared"
	const recorded = "group/legacy"
	var repositoryID string
	if err := s.locked(ctx, true, func(data *os.Root) error {
		base, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		next := domain.Clone(base.Snapshot)
		workspace, _ := next.Find(workspaceID)
		repositoryID = domain.ID("repo")
		workspace.Repositories = append(workspace.Repositories, domain.Repository{
			ID: repositoryID, DirectoryName: "project", Tags: []string{},
		})
		next.Catalog = domain.UpgradeCatalog(next.Catalog, map[string]string{repositoryID: shared})
		if err := s.commit(data, base, next); err != nil {
			return err
		}
		return writeGitLabMapping(data, GitLabMapping{1, repositoryID, recorded})
	}); err != nil {
		t.Fatal(err)
	}
	review, err := s.ReviewRestore(ctx, workspaceID, "", []string{repositoryID})
	if err != nil || len(review.Projects) != 1 || review.Projects[0].Problem == nil ||
		review.Projects[0].Problem.Code != "PLAN_BLOCKED" || len(review.CloneGroups) != 0 {
		t.Fatalf("conflicting source must not become a clone action: %+v, %v", review, err)
	}
	s.Git = &gitclient.Client{Run: func(_ context.Context, tool, _ string, _ ...string) ([]byte, error) {
		t.Fatalf("conflicting source must not invoke %s", tool)
		return nil, nil
	}}
	access, err := s.CheckRemoteAccess(ctx, workspaceID, "ssh", []string{repositoryID})
	if err != nil || len(access.Projects) != 1 || access.Projects[0].State != "unknown" ||
		access.Projects[0].Problem == nil || access.Projects[0].Problem.Code != "PLAN_BLOCKED" {
		t.Fatalf("conflicting source must remain unverified: %+v, %v", access, err)
	}
	clear, expected := "", recorded
	if _, err := s.GitLabProject(ctx, workspaceID, repositoryID, &clear, &expected); err != nil {
		t.Fatal(err)
	}
	review, err = s.ReviewRestore(ctx, workspaceID, "", []string{repositoryID})
	if err != nil || len(review.Projects) != 1 || review.Projects[0].Problem != nil || len(review.CloneGroups) != 1 {
		t.Fatalf("clearing the legacy mapping should restore the shared route: %+v, %v", review, err)
	}
	for _, project := range []string{recorded, shared} {
		raw, err := domain.Encode(GitLabTransfer{Format: gitLabTransferFormat, Version: 1, Entries: []GitLabTransferEntry{{RepositoryID: repositoryID, Project: project}}})
		if err != nil {
			t.Fatal(err)
		}
		preview, err := s.ImportGitLabTransfer(ctx, workspaceID, raw, "", nil)
		if err != nil || len(preview.Entries) != 1 {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		applied, err := s.ImportGitLabTransfer(ctx, workspaceID, raw, preview.Review, []string{repositoryID})
		if project != shared {
			if preview.Entries[0].State != "checkout-mismatch" || len(applied.Applied) != 0 {
				t.Fatalf("conflicting transfer: %+v %+v %v", preview, applied, err)
			}
			requireCode(t, err, "PLAN_BLOCKED")
		} else if err != nil || preview.Entries[0].State != "ready" || len(applied.Applied) != 1 {
			t.Fatalf("matching transfer: %+v %+v %v", preview, applied, err)
		}
		mapping, err := s.GitLabProject(ctx, workspaceID, repositoryID, nil, nil)
		if err != nil || (project != shared && mapping.Project != "") || (project == shared && mapping.Project != shared) {
			t.Fatalf("mapping: %+v %v", mapping, err)
		}
	}
}
